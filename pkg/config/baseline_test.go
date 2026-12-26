package config

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthzResolve(t *testing.T) {
	assert.Equal(t, "sqlite3", Authz{}.Resolve(Database{Driver: "sqlite3"}).Driver)
	assert.Equal(t, "authz.sqlite3", Authz{}.Resolve(Database{Driver: "mariadb"}).Name)
	assert.Equal(t, "custom.db", Authz{Name: "custom.db"}.Resolve(Database{Driver: "sqlite3"}).Name)

	shared := Authz{}.Resolve(Database{Driver: "postgres", Address: "db", Name: "app"})
	assert.Equal(t, "postgres", shared.Driver)
	assert.Equal(t, "db", shared.Address)
	assert.Equal(t, "app", shared.Name)

	explicit := Authz{Driver: "mysql", Name: "authz"}.Resolve(Database{Driver: "postgres"})
	assert.Equal(t, "mysql", explicit.Driver)
}

func TestLinkOrder(t *testing.T) {
	assert.Equal(t, []string{"email"}, Auth{Mode: "embedded"}.LinkOrder())
	assert.Equal(t, []string{"sub", "email"}, Auth{Mode: "external"}.LinkOrder())
	assert.Equal(t, []string{"upn"}, Auth{Mode: "external", LinkBy: []string{"upn"}}.LinkOrder())
}

func TestDefaultsDecode(t *testing.T) {
	viper.Reset()

	for key, val := range DefaultMap(Defaults()) {
		viper.SetDefault(key, val)
	}

	cfg := &Config{}
	require.NoError(t, viper.Unmarshal(cfg, DecodeOption()))

	assert.Equal(t, "embedded", cfg.Auth.Mode)
	assert.Equal(t, "file", cfg.Queue.Embedded.Store)
	assert.Equal(t, []string{"en", "de"}, cfg.I18n.Locales)
}
