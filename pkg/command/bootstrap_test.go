package command

import (
	"bytes"
	"context"
	"log/slog"
	"net/url"
	"regexp"
	"testing"

	"github.com/kleister/kleister-api/pkg/authn"
	"github.com/kleister/kleister-api/pkg/authn/dex"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func adminConfig(password, policy string) *config.Config {
	c := config.Defaults()
	c.Server.Host = "http://kleister.test"
	c.Server.Root = "/"
	c.Auth.Mode = config.AuthModeEmbedded
	c.Auth.Dex.LocalUsers = true
	c.Admin.Username = "root"
	c.Admin.Email = "root@example.com"
	c.Admin.Password = password
	c.Admin.PasswordPolicy = policy

	return c
}

// logged captures what the process logs, to prove no password is in it.
func logged(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	return &buf
}

func storedHash(t *testing.T, storage *store.Store, email string) []byte {
	t.Helper()

	password, err := localPasswords(adminConfig("", ""), storage).GetPassword(context.Background(), email)
	require.NoError(t, err)

	return password.Hash
}

func TestANewAdminWithoutPasswordGetsAGeneratedOneShownOnce(t *testing.T) {
	ctx := context.Background()
	storage := tokenStore(t)
	cfg := adminConfig("", config.PasswordPolicyInitial)
	logs := logged(t)

	var notice bytes.Buffer

	require.NoError(t, bootstrapAdmin(ctx, cfg, storage, localPasswords(cfg, storage), &notice))

	found := regexp.MustCompile(`Generated password for admin "root": ([A-Za-z0-9]{24}) `).FindStringSubmatch(notice.String())
	require.Len(t, found, 2, notice.String())
	require.NoError(t, bcrypt.CompareHashAndPassword(storedHash(t, storage, "root@example.com"), []byte(found[1])))
	require.NotContains(t, logs.String(), found[1], "the password never reaches the log")

	// A second start neither prints nor changes anything.
	before := storedHash(t, storage, "root@example.com")
	notice.Reset()

	require.NoError(t, bootstrapAdmin(ctx, cfg, storage, localPasswords(cfg, storage), &notice))
	require.Empty(t, notice.String())
	require.Equal(t, before, storedHash(t, storage, "root@example.com"))
}

func TestANewAdminWithAPasswordUsesItAndPrintsNothing(t *testing.T) {
	ctx := context.Background()
	storage := tokenStore(t)
	cfg := adminConfig("configured-pass", config.PasswordPolicyInitial)

	var notice bytes.Buffer

	require.NoError(t, bootstrapAdmin(ctx, cfg, storage, localPasswords(cfg, storage), &notice))
	require.Empty(t, notice.String())
	require.NoError(t, bcrypt.CompareHashAndPassword(storedHash(t, storage, "root@example.com"), []byte("configured-pass")))
}

func TestAnExistingAdminFollowsThePolicy(t *testing.T) {
	ctx := context.Background()

	for name, tc := range map[string]struct {
		policy, password, want string
	}{
		"initial never touches it":                {config.PasswordPolicyInitial, "other-pass", "first-pass"},
		"enforce with a password applies it":      {config.PasswordPolicyEnforce, "other-pass", "other-pass"},
		"enforce without a password does nothing": {config.PasswordPolicyEnforce, "", "first-pass"},
	} {
		t.Run(name, func(t *testing.T) {
			storage := tokenStore(t)
			first := adminConfig("first-pass", config.PasswordPolicyInitial)

			require.NoError(t, bootstrapAdmin(ctx, first, storage, localPasswords(first, storage), &bytes.Buffer{}))

			var notice bytes.Buffer

			next := adminConfig(tc.password, tc.policy)
			require.NoError(t, bootstrapAdmin(ctx, next, storage, localPasswords(next, storage), &notice))
			require.Empty(t, notice.String(), "an existing admin never gets a generated password")
			require.NoError(t, bcrypt.CompareHashAndPassword(storedHash(t, storage, "root@example.com"), []byte(tc.want)))
		})
	}
}

func TestAFailingRandomSourceRefusesToContinue(t *testing.T) {
	storage := tokenStore(t)
	cfg := adminConfig("", config.PasswordPolicyInitial)

	previous := generatePassword
	generatePassword = func() string { return "" }
	t.Cleanup(func() { generatePassword = previous })

	var notice bytes.Buffer

	require.ErrorContains(t, bootstrapAdmin(context.Background(), cfg, storage, localPasswords(cfg, storage), &notice), "generate")
	require.Empty(t, notice.String())

	exists, err := dex.HasPassword(context.Background(), localPasswords(cfg, storage), "root@example.com")
	require.NoError(t, err)
	require.False(t, exists, "no password was set")
}

func TestTheGeneratedPasswordSignsInThroughDex(t *testing.T) {
	ctx := context.Background()
	storage := tokenStore(t)
	cfg := adminConfig("", config.PasswordPolicyInitial)

	var notice bytes.Buffer

	require.NoError(t, bootstrapAdmin(ctx, cfg, storage, localPasswords(cfg, storage), &notice))

	found := regexp.MustCompile(`: ([A-Za-z0-9]{24}) `).FindStringSubmatch(notice.String())
	require.Len(t, found, 2)

	issuer, err := dex.New(ctx, cfg, storage.Handle(), dex.Options{PasswordGrant: true})
	require.NoError(t, err)
	t.Cleanup(issuer.Close)

	res, err := issuer.Client().PostForm(issuer.Issuer()+"/token", url.Values{
		"grant_type": {"password"},
		"client_id":  {authn.WebClientID},
		"username":   {"root@example.com"},
		"password":   {found[1]},
		"scope":      {"openid email"},
	})
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode)
	require.NoError(t, res.Body.Close())
}

func TestTokenCreateOnAFreshDatabaseShowsThePasswordOnStderrOnly(t *testing.T) {
	ctx := context.Background()
	storage := tokenStore(t)

	previous := cfg
	cfg = adminConfig("", config.PasswordPolicyInitial)
	cfg.Admin.Create = true
	t.Cleanup(func() { cfg = previous })

	r, w, err := osPipe()
	require.NoError(t, err)

	restore := swapStderr(w)
	owner, ownerErr := tokenOwner(ctx, storage, ownerCommand(t))
	restore()
	require.NoError(t, w.Close())
	require.NoError(t, ownerErr)
	require.Equal(t, "root", owner.Username)

	var shown bytes.Buffer

	_, err = shown.ReadFrom(r)
	require.NoError(t, err)
	require.Regexp(t, `Generated password for admin "root": [A-Za-z0-9]{24} `, shown.String())
}
