package config

import (
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The text of an environment variable or a flag becomes the type of the key.
func TestDecodeOption(t *testing.T) {
	v := viper.New()
	v.Set("auth.token.max_lifetime", "5m")
	v.Set("i18n.locales", "en,de")
	v.Set("database.options", "sslmode=disable, timeout=5s")

	cfg := Load()
	require.NoError(t, v.Unmarshal(cfg, DecodeOption()))

	assert.Equal(t, 5*time.Minute, cfg.Auth.Token.MaxLifetime)
	assert.Equal(t, []string{"en", "de"}, cfg.I18n.Locales)
	assert.Equal(t, map[string]string{"sslmode": "disable", "timeout": "5s"}, cfg.Database.Options)
}

func TestDecodeEmptyAndInvalid(t *testing.T) {
	v := viper.New()
	v.Set("i18n.locales", "")
	v.Set("database.options", "")

	cfg := Load()
	require.NoError(t, v.Unmarshal(cfg, DecodeOption()))

	assert.Empty(t, cfg.I18n.Locales)
	assert.Empty(t, cfg.Database.Options)

	v.Set("database.options", "bogus")
	assert.Error(t, v.Unmarshal(Load(), DecodeOption()))

	v.Set("database.options", "")
	v.Set("auth.token.max_lifetime", "soon")
	assert.Error(t, v.Unmarshal(Load(), DecodeOption()))
}
