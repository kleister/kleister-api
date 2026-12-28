package config

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// valid returns a configuration as it looks with only the defaults.
func valid(t *testing.T) *Config {
	t.Helper()

	cfg := Defaults()
	cfg.Normalize()

	return cfg
}

func TestValidateDefaults(t *testing.T) {
	require.NoError(t, valid(t).Validate())
}

func TestValidateProblems(t *testing.T) {
	cfg := valid(t)
	cfg.Auth.Mode = "external"
	cfg.Authz.Mode = "external"
	cfg.Queue.Driver = "nats"
	cfg.RateLimit.Enabled = true
	cfg.RateLimit.Driver = "redis"
	cfg.Admin.Create = true
	cfg.Admin.PasswordPolicy = "enforce"
	cfg.I18n.Default = "fr"

	err := cfg.Validate()
	require.Error(t, err)

	for _, msg := range []string{
		"auth.providers needs at least one provider",
		"authz.api is required",
		"queue.address is required",
		"ratelimit.address is required",
		"admin.password is required",
		"i18n.default",
	} {
		assert.ErrorContains(t, err, msg)
	}
}

func TestValidateEnums(t *testing.T) {
	cfg := valid(t)
	cfg.Auth.Provision = "jit"
	cfg.Auth.LinkBy = []string{"sub", "phone"}

	err := cfg.Validate()

	assert.ErrorContains(t, err, "auth.provision")
	assert.ErrorContains(t, err, "auth.link_by")
}

func TestReplicaSafety(t *testing.T) {
	cfg := valid(t)
	cfg.Server.Replicas = 3
	cfg.Database.Migrate = false

	err := cfg.Validate()
	require.Error(t, err)
	assert.ErrorContains(t, err, "database.driver=sqlite3")
	assert.ErrorContains(t, err, "queue.driver=embedded")
	assert.ErrorContains(t, err, "authorization datastore")

	cfg.Server.Strict = false
	require.NoError(t, cfg.Validate())
	assert.Len(t, cfg.ReplicaWarnings(), 3)

	cfg.Database.Driver = "postgres"
	cfg.Queue.Driver = "nats"
	cfg.Queue.Address = "nats://nats:4222"
	cfg.Authz = Authz{Mode: "embedded"}
	cfg.Normalize()

	assert.Empty(t, cfg.ReplicaWarnings())
}

func TestValidateMigrate(t *testing.T) {
	cfg := valid(t)
	require.True(t, cfg.Database.Migrate)
	require.NoError(t, cfg.Validate())

	// Not only with server.strict: several replicas never migrate on start.
	cfg.Server.Strict = false
	cfg.Server.Replicas = 2

	err := cfg.Validate()
	require.Error(t, err)
	assert.ErrorContains(t, err, "database.migrate must be false with server.replicas > 1, run the migrations with `kleister-api database migrate`")

	cfg.Database.Migrate = false
	require.NoError(t, cfg.Validate())

	cfg.Server.Replicas = 1
	cfg.Database.Migrate = false
	require.NoError(t, cfg.Validate())
}

func TestValidateProviders(t *testing.T) {
	good := AuthProvider{Driver: "oidc", Name: "a", ClientID: "id", ClientSecret: "s", Endpoints: AuthEndpoints{Issuer: "https://issuer"}}

	require.NoError(t, ValidateProviders([]AuthProvider{good, {Driver: "entraid", Name: "b", ClientID: "id", ClientSecret: "s"}}))

	dup := good
	bad := AuthProvider{Driver: "ldap", Name: "x"}
	err := ValidateProviders([]AuthProvider{good, dup, bad})
	require.Error(t, err)

	for _, msg := range []string{"not unique", `driver "ldap" is unknown`, "needs client_id and client_secret"} {
		assert.Contains(t, err.Error(), msg)
	}
}

func TestValidateConnectors(t *testing.T) {
	assert.Empty(t, validateConnectors([]AuthDexConnector{{Type: "github", ID: "a"}, {Type: "ldap", ID: "b"}}))

	problems := strings.Join(validateConnectors([]AuthDexConnector{{Type: "github", ID: "a"}, {Type: "ldap", ID: "a"}, {ID: "c"}}), ";")
	assert.Contains(t, problems, "not unique")
	assert.Contains(t, problems, "type is required")
}

func TestValidateDLQMaxAge(t *testing.T) {
	cfg := valid(t)
	require.Equal(t, 720*time.Hour, cfg.Queue.DLQMaxAge)

	cfg.Queue.DLQMaxAge = 0
	require.ErrorContains(t, cfg.Validate(), "queue.dlq_max_age")
}

func TestValidateAuthModes(t *testing.T) {
	cfg := valid(t)
	cfg.Auth.Mode = AuthModeExternal
	cfg.Auth.Providers = []AuthProvider{{Driver: "github", Name: "gh", ClientID: "id", ClientSecret: "s"}}

	err := cfg.Validate()
	require.ErrorContains(t, err, "does not speak OpenID Connect")

	cfg.Auth.Providers[0] = AuthProvider{Driver: "oidc", Name: "kc", ClientID: "id", ClientSecret: "s", Endpoints: AuthEndpoints{Issuer: "https://kc.example.com"}}
	require.NoError(t, cfg.Validate())

	cfg.Auth.Mode = AuthModeEmbedded
	cfg.Auth.Providers = []AuthProvider{{Driver: "github", Name: "gh", ClientID: "id", ClientSecret: "s"}, {Driver: "gitea", Name: "gt", ClientID: "id", ClientSecret: "s"}}

	err = cfg.Validate()
	require.ErrorContains(t, err, "endpoints.auth is required for the driver gitea")

	cfg.Auth.Providers = cfg.Auth.Providers[:1]
	require.NoError(t, cfg.Validate())

	cfg.Server.Host = ""
	require.ErrorContains(t, cfg.Validate(), "server.host is required")
}

func TestValidateDexExpiry(t *testing.T) {
	cfg := Defaults()
	require.NoError(t, cfg.Validate())

	cfg.Auth.Dex.Expiry.IDTokens = 0
	require.ErrorContains(t, cfg.Validate(), "auth.dex.expiry.id_tokens")

	cfg = Defaults()
	cfg.Auth.Dex.Expiry.RefreshIdle = 0
	require.ErrorContains(t, cfg.Validate(), "auth.dex.expiry.refresh_idle")

	cfg = Defaults()
	cfg.Auth.Dex.Expiry.RefreshAbsolute = -time.Hour
	require.ErrorContains(t, cfg.Validate(), "auth.dex.expiry.refresh_absolute")

	cfg = Defaults()
	cfg.Auth.Dex.Expiry.RefreshIdle = 48 * time.Hour
	cfg.Auth.Dex.Expiry.RefreshAbsolute = 24 * time.Hour
	require.ErrorContains(t, cfg.Validate(), "must not exceed")
}
