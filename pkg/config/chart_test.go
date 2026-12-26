package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

// values.config is the configuration file of the server, so every key under
// it must be a real key of Config. A typo or a chart only key fails here, the
// secrets belong to values.secrets.
func TestChartValuesAreConfigKeys(t *testing.T) {
	v := viper.New()
	v.SetConfigFile("../../chart/values.yaml")
	require.NoError(t, v.ReadInConfig())

	sub := v.Sub("config")
	require.NotNil(t, sub, "values.yaml has no config section")

	known := Keys()

	for _, key := range sub.AllKeys() {
		found := false

		for _, k := range known {
			// A map or a list is a leaf, the keys below it are free.
			found = found || key == k || strings.HasPrefix(key, k+".")
		}

		assert.True(t, found, "config.%s in chart/values.yaml is not a key of the configuration", key)
	}
}

// The secrets the chart mounts name the setting they replace, and that setting
// must be one that the process resolves (file:// and base64://).
func TestChartSecretsAreSecretKeys(t *testing.T) {
	var settings [][][]byte

	for _, file := range []string{"_config.tpl", "_project.tpl"} {
		content, err := os.ReadFile("../../chart/templates/" + file)
		require.NoError(t, err)

		settings = append(settings, regexp.MustCompile(`"setting" "([a-z0-9_.]+)"`).FindAllSubmatch(content, -1)...)
	}

	require.NotEmpty(t, settings)

	for _, m := range settings {
		assert.Contains(t, SecretKeys(), string(m[1]), "the chart refers to %s with file://, but it is not marked as secret", m[1])
	}
}

// renderedConfigs renders the chart with the values files and returns the
// config files of the ConfigMaps by name.
func renderedConfigs(t *testing.T, values ...string) map[string]string {
	t.Helper()

	helm, err := exec.LookPath("helm")

	if err != nil {
		t.Skip("helm is not installed")
	}

	chart := filepath.Join("..", "..", "chart")
	args := []string{"template", "release", chart}

	for _, file := range values {
		if !filepath.IsAbs(file) {
			file = filepath.Join(chart, file)
		}

		args = append(args, "-f", file)
	}

	out, err := exec.Command(helm, args...).CombinedOutput()
	require.NoError(t, err, string(out))

	files := map[string]string{}

	for _, doc := range strings.Split(string(out), "\n---\n") {
		var obj struct {
			Kind string            `json:"kind"`
			Data map[string]string `json:"data"`
		}

		require.NoError(t, yaml.Unmarshal([]byte(doc), &obj))

		if obj.Kind == "ConfigMap" {
			for name, content := range obj.Data {
				files[name] = content
			}
		}
	}

	return files
}

// load reads a rendered file the way the binaries do, with the secrets that
// it points to put in place of /etc/secrets.
func load(t *testing.T, content string) *Config {
	t.Helper()

	content = stageSecrets(t, content)

	v := viper.New()
	v.SetConfigType("yaml")

	for key, val := range DefaultMap(Defaults()) {
		v.SetDefault(key, val)
	}

	require.NoError(t, v.ReadConfig(strings.NewReader(content)))

	cfg := Load()
	require.NoError(t, v.UnmarshalExact(cfg), "a key of the rendered file is not a configuration key")

	return cfg
}

// stageSecrets creates the files that the secret references of a rendered file
// point to and returns the content with the references pointing at them.
func stageSecrets(t *testing.T, content string) string {
	t.Helper()

	secrets := t.TempDir()

	for _, ref := range regexp.MustCompile(`file:///etc/secrets/([a-z]+)/([a-z-]+)`).FindAllStringSubmatch(content, -1) {
		dir := filepath.Join(secrets, ref[1])
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ref[2]), []byte("0123456789abcdef0123456789abcdef"), 0o600))
	}

	return strings.ReplaceAll(content, "file:///etc/secrets", "file://"+secrets)
}

// TestChartRendersLoadableConfig renders both profiles and loads the files
// the way the binaries do: every key is a real key, every secret reference
// resolves and the result is valid.
func TestChartRendersLoadableConfig(t *testing.T) {
	for name, values := range map[string][]string{
		"standalone": {"ci/standalone-values.yaml"},
		"ha":         {"ci/ha-values.yaml"},
		"ha-created": {"ci/ha-created-values.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			files := renderedConfigs(t, values...)
			require.Contains(t, files, "server.yaml")

			server := load(t, files["server.yaml"])
			_, err := ResolveSecrets(server)
			require.NoError(t, err)
			server.Normalize()

			// The optional file of auth.config is delivered as auth.yaml and the
			// chart points the setting at it.
			if auth, ok := files["auth.yaml"]; ok {
				assert.Equal(t, "/etc/kleister/auth.yaml", server.Auth.Config)

				path := filepath.Join(t.TempDir(), "auth.yaml")
				require.NoError(t, os.WriteFile(path, []byte(stageSecrets(t, auth)), 0o600))
				server.Auth.Config = path
			}

			require.NoError(t, server.MergeAuthFile())

			assert.NoError(t, server.Validate())
			assert.Len(t, server.Encrypt.Passphrase, 32)
			assert.NotEmpty(t, server.Auth.Session.Secret)
			assert.NotContains(t, files["server.yaml"], "0123456789abcdef", "secrets stay references")

		})
	}
}

// A provider name that is used twice, inline and in the file of auth.config,
// is refused when the chart renders.
func TestChartRejectsDuplicateProviders(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}

	values := filepath.Join(t.TempDir(), "values.yaml")
	require.NoError(t, os.WriteFile(values, []byte(`config:
  auth:
    providers:
      - name: same
        driver: oidc
authFile:
  providers:
    - name: same
      driver: oidc
`), 0o600))

	chart := filepath.Join("..", "..", "chart")
	out, err := exec.Command("helm", "template", "release", chart, "-f", filepath.Join(chart, "ci/standalone-values.yaml"), "-f", values).CombinedOutput()

	require.Error(t, err)
	assert.Contains(t, string(out), "is used twice")
}
