package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func inline() *Config {
	cfg := Defaults()
	cfg.Auth.Providers = []AuthProvider{
		{Driver: "entraid", Name: "inline-provider", ClientID: "id", ClientSecret: "plain"},
	}
	cfg.Auth.Dex.Connectors = []AuthDexConnector{
		{Type: "ldap", ID: "inline-connector", Name: "LDAP"},
	}

	return cfg
}

func secretFile(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}

func TestMergeInlineOnly(t *testing.T) {
	cfg := inline()
	require.NoError(t, cfg.MergeAuthFile())
	require.NoError(t, cfg.Validate())

	assert.Len(t, cfg.Auth.Providers, 1)
	assert.Len(t, cfg.Auth.Dex.Connectors, 1)
}

func TestMergeFileOnly(t *testing.T) {
	cfg := Defaults()
	cfg.Auth.Mode = AuthModeExternal
	cfg.Auth.Config = secretFile(t, "providers:\n  - driver: oidc\n    name: a\n    client_id: i\n    client_secret: s\n    endpoints:\n      issuer: https://x\n")

	require.NoError(t, cfg.MergeAuthFile())
	require.NoError(t, cfg.Validate())
	assert.Len(t, cfg.Auth.Providers, 1)
}

// The three forms of auth.config give the same result, and the entries of the
// file are appended to the inline ones.
func TestMergeFormsOfAuthConfig(t *testing.T) {
	body := "providers:\n  - driver: oidc\n    name: file-provider\n    client_id: file://" + secretFile(t, "id-from-file") + "\n    client_secret: base64://" + base64.StdEncoding.EncodeToString([]byte("secret-from-base64")) + "\n    endpoints:\n      issuer: https://issuer.example.com\nconnectors:\n  - type: github\n    id: file-connector\n    name: GitHub\n    config:\n      clientSecret: file://" + secretFile(t, "connector-secret") + "\n"

	path := filepath.Join(t.TempDir(), "auth.yml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

	for name, ref := range map[string]string{
		"path":   path,
		"file":   "file://" + path,
		"base64": "base64://" + base64.StdEncoding.EncodeToString([]byte(body)),
	} {
		t.Run(name, func(t *testing.T) {
			cfg := inline()
			cfg.Auth.Config = ref

			require.NoError(t, cfg.MergeAuthFile())
			require.NoError(t, cfg.Validate())

			require.Len(t, cfg.Auth.Providers, 2)
			assert.Equal(t, "inline-provider", cfg.Auth.Providers[0].Name)
			assert.Equal(t, "file-provider", cfg.Auth.Providers[1].Name)
			assert.Equal(t, "id-from-file", cfg.Auth.Providers[1].ClientID)
			assert.Equal(t, "secret-from-base64", cfg.Auth.Providers[1].ClientSecret)

			require.Len(t, cfg.Auth.Dex.Connectors, 2)
			assert.Equal(t, "connector-secret", cfg.Auth.Dex.Connectors[1].Config["clientsecret"])
		})
	}
}

func TestInlineSecretsResolve(t *testing.T) {
	cfg := inline()
	cfg.Auth.Providers[0].ClientSecret = "file://" + secretFile(t, "from-file")
	cfg.Auth.Providers = append(cfg.Auth.Providers, AuthProvider{
		Driver: "entraid", Name: "second", ClientID: "id",
		ClientSecret: "base64://" + base64.StdEncoding.EncodeToString([]byte("from-base64")),
	})
	cfg.Auth.Dex.Connectors[0].Config = map[string]any{
		"nested": map[string]any{"secret": "file://" + secretFile(t, "nested-secret")},
		"list":   []any{"base64://" + base64.StdEncoding.EncodeToString([]byte("listed"))},
	}

	require.NoError(t, cfg.MergeAuthFile())

	assert.Equal(t, "from-file", cfg.Auth.Providers[0].ClientSecret)
	assert.Equal(t, "from-base64", cfg.Auth.Providers[1].ClientSecret)
	assert.Equal(t, "nested-secret", cfg.Auth.Dex.Connectors[0].Config["nested"].(map[string]any)["secret"])
	assert.Equal(t, "listed", cfg.Auth.Dex.Connectors[0].Config["list"].([]any)[0])
}

func TestDuplicatesAcrossInlineAndFile(t *testing.T) {
	cfg := inline()
	cfg.Auth.Config = secretFile(t, "providers:\n  - driver: entraid\n    name: inline-provider\n    client_id: i\n    client_secret: s\nconnectors:\n  - type: github\n    id: inline-connector\n")

	require.NoError(t, cfg.MergeAuthFile())

	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"inline-provider" is not unique`)
	assert.Contains(t, err.Error(), `"inline-connector" is not unique`)
}

func TestExternalNeedsAProviderAfterTheMerge(t *testing.T) {
	cfg := Defaults()
	cfg.Auth.Mode = AuthModeExternal

	require.NoError(t, cfg.MergeAuthFile())
	assert.ErrorContains(t, cfg.Validate(), "auth.providers needs at least one provider")
}

// A missing file is an error that names the key and never a value.
func TestMissingReferencesNameTheKey(t *testing.T) {
	cfg := inline()
	cfg.Auth.Providers[0].ClientSecret = "file:///does/not/exist"
	cfg.Auth.Dex.Connectors[0].Config = map[string]any{"clientSecret": "file:///does/not/exist"}

	err := cfg.MergeAuthFile()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "auth.providers[0].client_secret")
	assert.Contains(t, err.Error(), "auth.dex.connectors[0].config.clientSecret")

	cfg = Defaults()
	cfg.Auth.Config = "/does/not/exist.yml"
	assert.ErrorContains(t, cfg.MergeAuthFile(), "auth.config")

	cfg.Auth.Config = "base64://%%%"
	assert.ErrorContains(t, cfg.MergeAuthFile(), "auth.config")
}
