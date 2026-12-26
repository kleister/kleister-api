package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveSecrets(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "password")
	require.NoError(t, os.WriteFile(file, []byte("from-file"), 0o600))

	cfg := valid(t)
	cfg.Database.Password = "file://" + file
	cfg.Auth.Session.Secret = "base64://" + base64.StdEncoding.EncodeToString([]byte("from-base64"))
	cfg.Scim.Token = "plain"
	cfg.Server.Host = "file://not-a-secret"

	files, err := ResolveSecrets(cfg)
	require.NoError(t, err)

	assert.Equal(t, "from-file", cfg.Database.Password)
	assert.Equal(t, "from-base64", cfg.Auth.Session.Secret)
	assert.Equal(t, "plain", cfg.Scim.Token)
	assert.Equal(t, "file://not-a-secret", cfg.Server.Host, "only secret settings are resolved")
	assert.Equal(t, map[string]string{"database.password": file}, files)
}

func TestResolveSecretsMissingFile(t *testing.T) {
	cfg := valid(t)
	cfg.Upload.Secret = "file://" + filepath.Join(t.TempDir(), "missing")

	_, err := ResolveSecrets(cfg)

	require.Error(t, err)
	assert.ErrorContains(t, err, "upload.secret")
}

// secretLike matches the names of settings that hold a credential.
var secretLike = regexp.MustCompile(`(?i)(password|secret|token|passphrase|access)$`)

// notSecret lists the settings whose name looks like a credential but which
// are an URL, a name or a path.
var notSecret = map[string]bool{
	"auth.endpoints.token":     true,
	"authz.tls.key":            true,
	"queue.tls.key":            true,
	"server.key":               true,
	"upload.pathstyle":         true,
	"auth.dex.client":          true,
	"auth.dex.storage.options": true,
}

func TestSecretFieldsAreTagged(t *testing.T) {
	walk(reflect.ValueOf(Config{}), "", func(key string, field reflect.StructField, _ reflect.Value) {
		if field.Type.Kind() != reflect.String || notSecret[key] {
			return
		}

		if secretLike.MatchString(key) {
			assert.Equal(t, "true", field.Tag.Get("secret"), "%s looks like a credential and is not tagged secret:\"true\"", key)
		}
	})
}
