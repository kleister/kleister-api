package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const (
	configDir = "../../config"
	schemaURL = "https://dl.kleister.eu/schema/config.schema.json"
	authURL   = "https://dl.kleister.eu/schema/auth.schema.json"
)

// Both configuration files carry a reference to the published schema: a
// comment for the YAML file, the first key for the JSON file.
func TestExamplesReferenceTheirSchema(t *testing.T) {
	yml, err := os.ReadFile(filepath.Join(configDir, "config.yml"))
	require.NoError(t, err)
	assert.Contains(t, strings.SplitN(string(yml), "\n", 3)[1], "# yaml-language-server: $schema="+schemaURL)

	jsn, err := os.ReadFile(filepath.Join(configDir, "config.json"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(jsn), "{\n  \"$schema\": \""+schemaURL+"\""), "$schema is the first key of config.json")

	schema, err := os.ReadFile(filepath.Join(configDir, "config.schema.json"))
	require.NoError(t, err)
	assert.Contains(t, string(schema), `"$id": "`+schemaURL+`"`)

	ayml, err := os.ReadFile(filepath.Join(configDir, "auth.yml"))
	require.NoError(t, err)
	assert.Contains(t, strings.SplitN(string(ayml), "\n", 3)[1], "# yaml-language-server: $schema="+authURL)

	ajsn, err := os.ReadFile(filepath.Join(configDir, "auth.json"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(ajsn), "{\n  \"$schema\": \""+authURL+"\""))

	aschema, err := os.ReadFile(filepath.Join(configDir, "auth.schema.json"))
	require.NoError(t, err)
	assert.Contains(t, string(aschema), `"$id": "`+authURL+`"`)
}

// The providers file loads with several providers at once, as YAML and as
// JSON with the same content, and passes the validation.
func TestAuthExamplesLoad(t *testing.T) {
	var loaded []*AuthConfig

	for _, file := range []string{"auth.yml", "auth.json"} {
		v := viper.New()
		v.SetConfigFile(filepath.Join(configDir, file))
		require.NoError(t, v.ReadInConfig(), file)

		cfg := &AuthConfig{}
		require.NoError(t, v.Unmarshal(cfg, DecodeOption()), file)

		assert.Len(t, cfg.Providers, 2, "%s holds two providers", file)
		assert.Len(t, cfg.Connectors, 2, "%s holds two connectors", file)
		assert.NoError(t, ValidateProviders(cfg.Providers), file)
		assert.Empty(t, validateConnectors(cfg.Connectors), file)

		loaded = append(loaded, cfg)
	}

	assert.Equal(t, loaded[0], loaded[1], "auth.yml and auth.json hold the same")
}

// read loads an example the way the binaries do and returns the typed
// configuration and the keys of the file.
func read(t *testing.T, file string) (*Config, []string) {
	t.Helper()

	v := viper.New()
	v.SetConfigFile(filepath.Join(configDir, file))
	require.NoError(t, v.ReadInConfig(), file)

	cfg := &Config{}
	require.NoError(t, v.Unmarshal(cfg, DecodeOption()), file)

	return cfg, v.AllKeys()
}

// The loader reads the examples: the $schema key of the JSON file and the
// comments of the YAML file do not get in its way, ~ and null are unset, and
// every other key is a real setting.
func TestExamplesLoad(t *testing.T) {
	known := Keys()

	for _, file := range []string{"config.yml", "config.json"} {
		_, keys := read(t, file)

		for _, key := range keys {
			if key == "$schema" {
				continue
			}

			found := false

			for _, k := range known {
				found = found || key == k || strings.HasPrefix(key, k+".")
			}

			assert.True(t, found, "%s: %s is not a setting", file, key)
		}
	}
}

// The example files are the defaults: loading one gives exactly what Defaults
// returns, apart from the settings that have a generated default. The YAML
// and the JSON file hold the same.
func TestExamplesAreTheDefaults(t *testing.T) {
	want := DefaultMap(Defaults())

	for _, key := range GeneratedKeys() {
		want[key] = ""
	}

	yml, _ := read(t, "config.yml")
	jsn, _ := read(t, "config.json")

	for file, cfg := range map[string]*Config{"config.yml": yml, "config.json": jsn} {
		got := DefaultMap(cfg)

		for key, value := range want {
			assert.Equal(t, emptyAsMissing(value), emptyAsMissing(got[key]), "%s: %s differs from its default", file, key)
		}
	}
}

// The YAML and the JSON file hold the same content, apart from the reference
// to the schema, which is a comment in the one and a key in the other.
func TestExamplesHoldTheSameContent(t *testing.T) {
	rawYAML, err := os.ReadFile(filepath.Join(configDir, "config.yml"))
	require.NoError(t, err)

	var fromYAML map[string]any
	require.NoError(t, yaml.Unmarshal(rawYAML, &fromYAML))

	rawJSON, err := os.ReadFile(filepath.Join(configDir, "config.json"))
	require.NoError(t, err)

	var fromJSON map[string]any
	require.NoError(t, json.Unmarshal(rawJSON, &fromJSON))

	assert.Equal(t, schemaURL, fromJSON["$schema"])
	delete(fromJSON, "$schema")

	a, err := json.Marshal(fromYAML)
	require.NoError(t, err)

	b, err := json.Marshal(fromJSON)
	require.NoError(t, err)

	assert.JSONEq(t, string(a), string(b))
}

// emptyAsMissing treats an empty list or map like a missing one.
func emptyAsMissing(value any) any {
	rv := reflect.ValueOf(value)

	switch rv.Kind() {
	case reflect.Slice, reflect.Map:
		if rv.Len() == 0 {
			return nil
		}
	}

	return value
}

// The files of the packages hold known settings only, start with the schema
// reference and a blank line, end with the document end marker and carry no
// comment but the hints of the settings with a closed set of values.
func TestPackagingFilesLoad(t *testing.T) {
	files, err := filepath.Glob("../../packaging/config/*.yaml")
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)

		lines := strings.Split(string(raw), "\n")
		require.Equal(t, "---", lines[0], file)
		require.Contains(t, lines[1], "yaml-language-server: $schema=", file)
		require.Empty(t, lines[2], file)
		require.Equal(t, "\n...\n", string(raw[len(raw)-5:]), file)

		for _, line := range lines[3:] {
			if i := strings.Index(line, "#"); i >= 0 {
				assert.Contains(t, line[i:], "|", "%s: %q is not an enum hint", file, line)
			}
		}

		if filepath.Base(file) == "auth.yaml" {
			continue
		}

		v := viper.New()
		v.SetConfigFile(file)
		require.NoError(t, v.ReadInConfig(), file)
		require.NoError(t, v.Unmarshal(&Config{}, DecodeOption()), file)

		known := Keys()

		for _, key := range v.AllKeys() {
			found := false

			for _, k := range known {
				found = found || key == k || strings.HasPrefix(key, k+".")
			}

			assert.True(t, found, "%s: %s is not a setting", file, key)
		}
	}
}
