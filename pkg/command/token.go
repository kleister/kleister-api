package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/kleister/kleister-api/pkg/command/common"
	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/kleister/kleister-api/pkg/validate"
	"github.com/spf13/cobra"
)

var (
	tokenCmd = &cobra.Command{
		Use:   "token",
		Short: "Manage personal access tokens",
		Long: `Creates, lists and revokes personal access tokens directly in the database,
so scripts like Terraform or Ansible can start headless without the web
interface. It works while the server runs and uses the same rules as the API.

  export KLEISTER_API_SERVER_TOKEN=$(kleister-api token create --name terraform)`,
	}

	tokenCreateCmd = &cobra.Command{
		Use:   "create",
		Short: "Create a personal access token",
		Long: `Creates a personal access token and prints only the token to stdout, it is
never shown again. Messages go to stderr.`,
		Run:  tokenCreateAction,
		Args: cobra.NoArgs,
	}

	tokenListCmd = &cobra.Command{
		Use:   "list",
		Short: "List the tokens of a user",
		Run:   tokenListAction,
		Args:  cobra.NoArgs,
	}

	tokenRevokeCmd = &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke a token of a user",
		Run:   tokenRevokeAction,
		Args:  cobra.ExactArgs(1),
	}
)

func init() {
	rootCmd.AddCommand(tokenCmd)

	tokenCmd.AddCommand(tokenCreateCmd)
	tokenCmd.AddCommand(tokenListCmd)
	tokenCmd.AddCommand(tokenRevokeCmd)

	d := config.Defaults()

	flags.Database(tokenCmd, d)

	for _, cmd := range []*cobra.Command{tokenCreateCmd, tokenListCmd, tokenRevokeCmd} {
		cmd.Flags().String("user", "", "Username or id of the owner, the bootstrap admin (admin.username) by default")
	}

	tokenCreateCmd.Flags().String("name", "", "Name of the token")
	tokenCreateCmd.Flags().String("scope", model.UserTokenScopeWrite, "Scope of the token, read or write")
	tokenCreateCmd.Flags().Duration("expires", 0, "Lifetime of the token, capped by auth.token.max_lifetime, which is the default")
	tokenCreateCmd.Flags().String("kind", "pat", "Kind of the token, pat")

	_ = tokenCreateCmd.MarkFlagRequired("name")
}

// quietLogs moves the logs to stderr, stdout is for the result of a command.
func quietLogs() {
	logOut = os.Stderr

	_ = setupLogger()
}

func tokenOwner(ctx context.Context, storage *store.Store, cmd *cobra.Command) (*model.User, error) {
	name, _ := cmd.Flags().GetString("user")
	bootstrap := false

	if name == "" {
		bootstrap = cfg.Admin.Create

		name = cfg.Admin.Username
	}

	if name == "" {
		return nil, fmt.Errorf("no user given and admin.username is empty")
	}

	owner, err := storage.Users.Show(ctx, name)

	if errors.Is(err, store.ErrUserNotFound) && bootstrap {
		// The bootstrap admin exists before the first start of the server.
		// The password of a new admin goes to stderr, stdout is the token.
		if aerr := bootstrapAdmin(ctx, cfg, storage, localPasswords(cfg, storage), os.Stderr); aerr != nil {
			return nil, aerr
		}

		owner, err = storage.Users.Show(ctx, name)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to find user %q: %w", name, err)
	}

	if !owner.Active {
		return nil, fmt.Errorf("user %q is not active", name)
	}

	if owner.Kind == model.UserKindService {
		return nil, fmt.Errorf("user %q is a service account, manage its tokens through the API", name)
	}

	return owner, nil
}

func tokenCreateAction(ccmd *cobra.Command, _ []string) {
	quietLogs()

	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	owner, err := tokenOwner(ccmd.Context(), storage, ccmd)

	if err != nil {
		common.Fail(err, "Failed to find the owner")
	}

	name, _ := ccmd.Flags().GetString("name")
	scope, _ := ccmd.Flags().GetString("scope")
	lifetime, _ := ccmd.Flags().GetDuration("expires")
	kind, _ := ccmd.Flags().GetString("kind")

	secret, err := issueToken(ccmd.Context(), storage, cfg, owner, kind, name, scope, lifetime)

	if err != nil {
		common.Fail(err, "Failed to create the token")
	}

	// Only the token goes to stdout, so it can be captured by a script.
	_, _ = fmt.Fprintln(ccmd.OutOrStdout(), secret)
}

// issueToken creates the token of an owner with the rules of the API.
func issueToken(ctx context.Context, storage *store.Store, c *config.Config, owner *model.User, kind, name, scope string, lifetime time.Duration) (string, error) {
	if kind != "pat" {
		return "", fmt.Errorf("unsupported token kind %q, use pat", kind)
	}

	var expires time.Time

	if lifetime < 0 {
		return "", fmt.Errorf("expires must not be negative")
	}

	if lifetime > 0 {
		expires = time.Now().Add(lifetime)
	}

	record, secret, err := storage.Tokens.Issue(ctx, owner, name, scope, expires, c.Auth.Token.MaxLifetime)

	if err != nil {
		var invalid validate.Errors

		if errors.As(err, &invalid) {
			parts := make([]string, 0, len(invalid.Errors))

			for _, verr := range invalid.Errors {
				parts = append(parts, fmt.Sprintf("%s %s", verr.Field, verr.Error))
			}

			return "", fmt.Errorf("invalid token: %s", strings.Join(parts, ", "))
		}

		return "", err
	}

	// The id of the token is logged, never the token.
	slog.Info(
		"Created access token",
		slog.String("owner", owner.ID),
		slog.String("token", record.ID),
	)

	return secret, nil
}

func tokenListAction(ccmd *cobra.Command, _ []string) {
	quietLogs()

	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	owner, err := tokenOwner(ccmd.Context(), storage, ccmd)

	if err != nil {
		common.Fail(err, "Failed to find the owner")
	}

	records, err := storage.Tokens.List(ccmd.Context(), owner)

	if err != nil {
		common.Fail(err, "Failed to list the tokens")
	}

	printTokens(ccmd.OutOrStdout(), records)
}

func printTokens(w io.Writer, records []*model.UserToken) {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

	_, _ = fmt.Fprintln(table, "ID\tNAME\tSCOPE\tPREFIX\tEXPIRES")

	for _, record := range records {
		expires := "never"

		if record.ExpiresAt != nil {
			expires = record.ExpiresAt.UTC().Format(time.RFC3339)
		}

		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", record.ID, record.Name, record.Scope, record.Prefix, expires)
	}

	_ = table.Flush()
}

func tokenRevokeAction(ccmd *cobra.Command, args []string) {
	quietLogs()

	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	owner, err := tokenOwner(ccmd.Context(), storage, ccmd)

	if err != nil {
		common.Fail(err, "Failed to find the owner")
	}

	if err := storage.Tokens.Revoke(ccmd.Context(), owner, args[0]); err != nil {
		common.Fail(err, "Failed to revoke the token")
	}

	slog.Info(
		"Revoked access token",
		slog.String("owner", owner.ID),
		slog.String("token", args[0]),
	)
}
