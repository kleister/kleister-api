// Package dex runs Dex inside the process as the OpenID Connect issuer of the
// server. The server holds no sessions and checks no passwords, it verifies
// the tokens of this issuer like the ones of any other.
package dex

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	dexserver "github.com/dexidp/dex/server"
	"github.com/dexidp/dex/server/connectors"
	"github.com/dexidp/dex/server/signer"
	"github.com/dexidp/dex/server/tokens"
	"github.com/dexidp/dex/storage"
	"github.com/kleister/kleister-api/pkg/authn"
	dexstore "github.com/kleister/kleister-api/pkg/authn/dex/store"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/uptrace/bun"
	"golang.org/x/crypto/bcrypt"
)

// Embedded is the Dex of the process.
type Embedded struct {
	server  *dexserver.Server
	storage storage.Storage
	issuer  string
	cancel  context.CancelFunc
}

// Options for the embedded Dex.
type Options struct {
	// PasswordGrant enables the resource owner password grant of the local
	// users, for tests and headless setups, it skips every upstream login.
	PasswordGrant bool
	// Logger of Dex, slog.Default when nil.
	Logger *slog.Logger
	// Redirects are the redirect URIs the web client may use, the public URL
	// of the server is always allowed.
	Redirects []string
}

// New starts Dex on the database, whose table dex_objects the migrations
// create, with: connectors from the providers
// and the connectors of the configuration, the public client of the web
// interface and the local users of auth.dex.static_users.
func New(ctx context.Context, cfg *config.Config, db *bun.DB, opts Options) (*Embedded, error) {
	logger := opts.Logger

	if logger == nil {
		logger = slog.Default()
	}

	var store storage.Storage = dexstore.New(db)

	issuer := authn.DexIssuerURL(cfg)

	list, err := Connectors(cfg, issuer)

	if err != nil {
		_ = store.Close()

		return nil, err
	}

	if cfg.Auth.Dex.LocalUsers {
		list = append(list, storage.Connector{ID: connectors.LocalConnector, Name: "Email", Type: connectors.LocalConnector})
	}

	store = storage.WithStaticConnectors(store, list)

	host := strings.TrimRight(cfg.Server.Host, "/")
	redirects := append([]string{host + "/auth/callback", host + "/", host + "/index.html"}, opts.Redirects...)

	if err := store.CreateClient(ctx, storage.Client{
		ID:                     authn.WebClientID,
		Name:                   "web",
		Public:                 true,
		RedirectURIs:           redirects,
		PostLogoutRedirectURIs: []string{host + "/", host + "/auth/signin"},
	}); err != nil && !errors.Is(err, storage.ErrAlreadyExists) {
		_ = store.Close()

		return nil, fmt.Errorf("failed to register the web client: %w", err)
	}

	if err := store.UpdateClient(ctx, authn.WebClientID, func(c storage.Client) (storage.Client, error) {
		c.RedirectURIs = redirects
		c.PostLogoutRedirectURIs = []string{host + "/", host + "/auth/signin"}
		c.Public = true

		return c, nil
	}); err != nil {
		_ = store.Close()

		return nil, fmt.Errorf("failed to update the web client: %w", err)
	}

	policy, err := refreshPolicy(cfg.Auth.Dex.Expiry, logger)

	if err != nil {
		_ = store.Close()

		return nil, err
	}

	run, cancel := context.WithCancel(context.Background())

	local := signer.LocalConfig{KeysRotationPeriod: "6h"}
	idTokens := cfg.Auth.Dex.Expiry.IDTokens

	sig, err := local.Open(run, store, idTokens, func() time.Time { return time.Now().UTC() }, logger)

	if err != nil {
		cancel()
		_ = store.Close()

		return nil, fmt.Errorf("failed to open the signer of Dex: %w", err)
	}

	assets, err := webFS()

	if err != nil {
		cancel()
		_ = store.Close()

		return nil, err
	}

	config := dexserver.Config{
		Web:                    dexserver.WebConfig{WebFS: assets, Theme: theme, Issuer: Name},
		Issuer:                 issuer,
		Storage:                store,
		Logger:                 logger,
		Signer:                 sig,
		IDTokensValidFor:       idTokens,
		RefreshTokenPolicy:     policy,
		SupportedResponseTypes: []string{"code"},
		AllowedGrantTypes:      []string{"authorization_code", "refresh_token"},
		SkipApprovalScreen:     true,
		AllowedOrigins:         []string{host},
		// An upstream that is down must not take the other logins with it.
		ContinueOnConnectorFailure: true,
	}

	if opts.PasswordGrant {
		config.AllowedGrantTypes = append(config.AllowedGrantTypes, "password")
		config.PasswordConnector = connectors.LocalConnector
	}

	srv, err := dexserver.NewServer(run, config)

	if err != nil {
		cancel()
		_ = store.Close()

		return nil, fmt.Errorf("failed to start Dex: %w", err)
	}

	e := &Embedded{server: srv, storage: store, issuer: issuer, cancel: cancel}

	for _, u := range cfg.Auth.Dex.StaticUsers {
		if err := e.SetPassword(ctx, u.ID, u.Username, u.Email, u.Hash, true); err != nil {
			e.Close()

			return nil, fmt.Errorf("failed to seed the static user %s: %w", u.Username, err)
		}
	}

	return e, nil
}

// refreshPolicy maps the lifetime of a session onto the refresh tokens of Dex,
// which rotate on every use.
func refreshPolicy(expiry config.AuthDexExpiry, logger *slog.Logger) (*tokens.RefreshStrategy, error) {
	policy, err := tokens.NewRefreshTokenPolicy(
		logger,
		true,
		expiry.RefreshIdle.String(),
		expiry.RefreshAbsolute.String(),
		"",
	)

	if err != nil {
		return nil, fmt.Errorf("failed to set the refresh token policy of Dex: %w", err)
	}

	return policy, nil
}

// Handler serves the issuer, it expects the whole path of the issuer URL.
func (e *Embedded) Handler() http.Handler {
	return e.server
}

// Issuer is the issuer URL.
func (e *Embedded) Issuer() string {
	return e.issuer
}

// Client reaches the issuer without leaving the process, so that the
// verification works behind a proxy or a firewall that the public URL does
// not route back to this server.
func (e *Embedded) Client() *http.Client {
	return &http.Client{Transport: inProcess{handler: e.server, issuer: e.issuer}, Timeout: 10 * time.Second}
}

// Close stops Dex and closes its storage.
func (e *Embedded) Close() {
	e.cancel()
	_ = e.storage.Close()
}

// SetPassword stores a local user, see SetPassword of the package.
func (e *Embedded) SetPassword(ctx context.Context, id, username, email, hash string, overwrite bool) error {
	return SetPassword(ctx, e.storage, id, username, email, hash, overwrite)
}

// HasPassword tells whether a local user with the e-mail address exists.
func HasPassword(ctx context.Context, st storage.Storage, email string) (bool, error) {
	if _, err := st.GetPassword(ctx, email); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return false, nil
		}

		return false, err
	}

	return true, nil
}

// SetPassword stores a local user in the storage of Dex, the hash is bcrypt. A
// user that exists is only changed when overwrite is set, which is how
// admin.password_policy initial and enforce differ. The e-mail address is what
// the user types to sign in. It needs no running Dex, the commands use it too.
func SetPassword(ctx context.Context, st storage.Storage, id, username, email, hash string, overwrite bool) error {
	if _, err := bcrypt.Cost([]byte(hash)); err != nil {
		return errors.New("the password hash is not a bcrypt hash")
	}

	password := storage.Password{
		Email:             email,
		Hash:              []byte(hash),
		Username:          username,
		PreferredUsername: username,
		UserID:            id,
	}

	if password.UserID == "" {
		password.UserID = "local-" + username
	}

	existing, err := st.GetPassword(ctx, email)

	switch {
	case errors.Is(err, storage.ErrNotFound):
		return st.CreatePassword(ctx, password)
	case err != nil:
		return err
	case !overwrite:
		return nil
	}

	password.UserID = existing.UserID

	return st.UpdatePassword(ctx, email, func(storage.Password) (storage.Password, error) {
		return password, nil
	})
}

// DeletePassword removes a local user, its sessions end at the next refresh.
func (e *Embedded) DeletePassword(ctx context.Context, email string) error {
	if err := e.storage.DeletePassword(ctx, email); err != nil && !errors.Is(err, storage.ErrNotFound) {
		return err
	}

	return nil
}

// inProcess answers the requests for the issuer from the handler.
type inProcess struct {
	handler http.Handler
	issuer  string
}

func (t inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(r.URL.String(), t.issuer) {
		return http.DefaultTransport.RoundTrip(r)
	}

	rec := httptest.NewRecorder()
	t.handler.ServeHTTP(rec, r)

	res := rec.Result()
	res.Request = r

	return res, nil
}
