package command

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/kleister/kleister-api/pkg/command/common"
	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/spf13/cobra"
)

var (
	tokenCmd = &cobra.Command{
		Use:   "token",
		Short: "Manage access tokens without the web interface",
		Long: `Creates, lists and revokes access tokens straight in the database, so a
fresh installation can be scripted before anybody signed in. It works while the
server runs and uses the same service layer as the API.

The token is printed on stdout and nothing else is, logs and notes go to
stderr, so it can be captured: TOKEN=$(kleister-api token create).`,
		Annotations: map[string]string{annotationLogs: "stderr"},
		Args:        cobra.NoArgs,
	}

	tokenCreateCmd = &cobra.Command{
		Use:   "create",
		Short: "Create an access token and print it",
		Run:   tokenCreateAction,
		Args:  cobra.NoArgs,
	}

	tokenListCmd = &cobra.Command{
		Use:   "list",
		Short: "List the access tokens of a user",
		Run:   tokenListAction,
		Args:  cobra.NoArgs,
	}

	tokenRevokeCmd = &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke an access token of a user",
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
	flags.Encrypt(tokenCmd, d)
	flags.Admin(tokenCmd, d)

	tokenCmd.PersistentFlags().String("user", "", "Owner of the token, the bootstrap admin when empty")

	tokenCreateCmd.Flags().String("name", "cli", "Name of the token")
	tokenCreateCmd.Flags().String("scope", model.AccessScopeWrite, "Scope of the token, read or write")
	tokenCreateCmd.Flags().Duration("expires", 0, "Lifetime of the token, at most auth.token.max_lifetime which is also the default")
}

// tokenOwner finds the user whose tokens a command works on.
func tokenOwner(ctx context.Context, storage *store.Store, name string) (*model.User, error) {
	if name == "" {
		name = cfg.Admin.Username
	}

	if name == "" {
		return nil, fmt.Errorf("no user given and admin.username is not set")
	}

	owner, err := storage.Users.Show(ctx, name)

	if err != nil {
		return nil, fmt.Errorf("failed to find user %s: %w", name, err)
	}

	if !owner.Active {
		return nil, fmt.Errorf("user %s is not active", name)
	}

	return owner, nil
}

// tokenOptions are the settings of a token to create.
type tokenOptions struct {
	User        string
	Name        string
	Scope       string
	Expires     time.Duration
	MaxLifetime time.Duration
}

// createToken creates the token and writes only the secret to out, notes go
// to notes. It never logs the secret.
func createToken(ctx context.Context, storage *store.Store, opts tokenOptions, out, notes io.Writer) error {
	owner, err := tokenOwner(ctx, storage, opts.User)

	if err != nil {
		return err
	}

	params := store.CreateParams{
		Name:        opts.Name,
		Scope:       opts.Scope,
		MaxLifetime: opts.MaxLifetime,
	}

	if opts.Expires > 0 {
		if opts.MaxLifetime > 0 && opts.Expires > opts.MaxLifetime {
			_, _ = fmt.Fprintf(notes, "The lifetime is capped at %s (auth.token.max_lifetime)\n", opts.MaxLifetime)

			opts.Expires = opts.MaxLifetime
		}

		params.ExpiresAt = time.Now().Add(opts.Expires)
	}

	record, secret, err := storage.Tokens.Create(ctx, owner, params)

	if err != nil {
		return fmt.Errorf("failed to create the token: %w", err)
	}

	_, _ = fmt.Fprintf(notes, "Created token %s for %s, expires %s\n", record.ID, owner.Username, record.ExpiresAt.Format(time.RFC3339))
	_, err = fmt.Fprintln(out, secret)

	return err
}

// listTokens prints the tokens of the user, never their secrets.
func listTokens(ctx context.Context, storage *store.Store, name string, out io.Writer) error {
	owner, err := tokenOwner(ctx, storage, name)

	if err != nil {
		return err
	}

	records, err := storage.Tokens.List(ctx, owner.ID)

	if err != nil {
		return fmt.Errorf("failed to list the tokens: %w", err)
	}

	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)

	_, _ = fmt.Fprintln(table, "ID\tNAME\tHINT\tSCOPE\tEXPIRES\tLAST USED")

	for _, record := range records {
		expires, used := "never", "never"

		if !record.ExpiresAt.IsZero() {
			expires = record.ExpiresAt.Format(time.RFC3339)
		}

		if !record.LastUsedAt.IsZero() {
			used = record.LastUsedAt.Format(time.RFC3339)
		}

		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", record.ID, record.Name, record.Hint, record.Scope, expires, used)
	}

	return table.Flush()
}

func tokenCreateAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	opts := tokenOptions{}
	opts.User, _ = ccmd.Flags().GetString("user")
	opts.Name, _ = ccmd.Flags().GetString("name")
	opts.Scope, _ = ccmd.Flags().GetString("scope")
	opts.Expires, _ = ccmd.Flags().GetDuration("expires")
	opts.MaxLifetime = cfg.Auth.Token.MaxLifetime

	if err := createToken(ccmd.Context(), storage, opts, ccmd.OutOrStdout(), ccmd.ErrOrStderr()); err != nil {
		common.Fail(err, "Failed to create the token")
	}
}

func tokenListAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	user, _ := ccmd.Flags().GetString("user")

	if err := listTokens(ccmd.Context(), storage, user, ccmd.OutOrStdout()); err != nil {
		common.Fail(err, "Failed to list the tokens")
	}
}

func tokenRevokeAction(ccmd *cobra.Command, args []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	user, _ := ccmd.Flags().GetString("user")

	owner, err := tokenOwner(ccmd.Context(), storage, user)

	if err != nil {
		common.Fail(err, "Failed to revoke the token")
	}

	if err := storage.Tokens.Revoke(ccmd.Context(), owner.ID, args[0]); err != nil {
		common.Fail(err, "Failed to revoke the token")
	}

	_, _ = fmt.Fprintf(ccmd.ErrOrStderr(), "Revoked token %s of %s\n", args[0], owner.Username)
}
