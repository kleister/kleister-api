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
	"strconv"
	"strings"
	"time"

	dexserver "github.com/dexidp/dex/server"
	"github.com/dexidp/dex/server/connectors"
	"github.com/dexidp/dex/server/signer"
	"github.com/dexidp/dex/server/tokens"
	"github.com/dexidp/dex/storage"
	"github.com/dexidp/dex/storage/memory"
	dexsql "github.com/dexidp/dex/storage/sql"
	"github.com/kleister/kleister-api/pkg/authn"
	"github.com/kleister/kleister-api/pkg/config"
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

// New opens the storage of Dex and starts it: connectors from the providers
// and the connectors of the configuration, the public client of the web
// interface and the local users of auth.dex.static_users.
func New(ctx context.Context, cfg *config.Config, db config.Database, opts Options) (*Embedded, error) {
	logger := opts.Logger

	if logger == nil {
		logger = slog.Default()
	}

	store, err := openStorage(cfg.Auth.Dex.Storage, db, logger)

	if err != nil {
		return nil, fmt.Errorf("failed to open the storage of Dex: %w", err)
	}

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

	run, cancel := context.WithCancel(context.Background())

	local := signer.LocalConfig{KeysRotationPeriod: "6h"}
	idTokens := cfg.Auth.Dex.Expiry.IDTokens

	sig, err := local.Open(run, store, idTokens, func() time.Time { return time.Now().UTC() }, logger)

	if err != nil {
		cancel()
		_ = store.Close()

		return nil, fmt.Errorf("failed to open the signer of Dex: %w", err)
	}

	policy, err := tokens.NewRefreshTokenPolicy(
		logger,
		true,
		cfg.Auth.Dex.Expiry.RefreshIdle.String(),
		cfg.Auth.Dex.Expiry.RefreshAbsolute.String(),
		"3s",
	)

	if err != nil {
		cancel()
		_ = store.Close()

		return nil, fmt.Errorf("failed to set up the refresh token policy of Dex: %w", err)
	}

	config := dexserver.Config{
		RefreshTokenPolicy:     policy,
		Issuer:                 issuer,
		Storage:                store,
		Logger:                 logger,
		Signer:                 sig,
		IDTokensValidFor:       idTokens,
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

// SetPassword stores a local user, the hash is bcrypt. A user that exists is
// only changed when overwrite is set, which is how admin.password_policy
// initial and enforce differ. The e-mail address is what the user types to sign
// in.
func (e *Embedded) SetPassword(ctx context.Context, id, username, email, hash string, overwrite bool) error {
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

	existing, err := e.storage.GetPassword(ctx, email)

	switch {
	case errors.Is(err, storage.ErrNotFound):
		return e.storage.CreatePassword(ctx, password)
	case err != nil:
		return err
	case !overwrite:
		return nil
	}

	password.UserID = existing.UserID

	return e.storage.UpdatePassword(ctx, email, func(storage.Password) (storage.Password, error) {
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

func openStorage(cfg config.AuthDexStorage, db config.Database, logger *slog.Logger) (storage.Storage, error) {
	driver := cfg.Driver

	if driver == "" {
		driver = db.Driver
		cfg = config.AuthDexStorage{
			Address:  db.Address,
			Port:     db.Port,
			Username: db.Username,
			Password: db.Password,
			Name:     db.Name,
			Options:  db.Options,
		}
	}

	switch driver {
	case "memory":
		return memory.New(logger), nil
	case "sqlite", "sqlite3":
		if !sqliteAvailable {
			return nil, errors.New("SQLite needs a build with CGO, use auth.dex.storage.driver postgres, mysql or memory")
		}

		return (&dexsql.SQLite3{File: cfg.Name + ".dex"}).Open(logger)
	case "postgres", "postgresql":
		mode := cfg.Options["sslmode"]

		if mode == "" {
			mode = "disable"
		}

		return (&dexsql.Postgres{NetworkDB: network(cfg), SSL: dexsql.SSL{Mode: mode}}).Open(logger)
	case "mysql", "mariadb":
		mode := cfg.Options["tls"]

		if mode == "" {
			mode = "false"
		}

		return (&dexsql.MySQL{NetworkDB: network(cfg), SSL: dexsql.SSL{Mode: mode}}).Open(logger)
	}

	return nil, fmt.Errorf("the driver %q is not supported", driver)
}

func network(cfg config.AuthDexStorage) dexsql.NetworkDB {
	port, _ := strconv.Atoi(cfg.Port)

	return dexsql.NetworkDB{
		Database: cfg.Name,
		User:     cfg.Username,
		Password: cfg.Password,
		Host:     cfg.Address,
		Port:     uint16(port),
	}
}
