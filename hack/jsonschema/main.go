// Command jsonschema generates the JSON schema of the configuration files from
// the Go types, so that editors can complete and check config/config.yml and
// config/auth.yml. Run it with `mise run schema:config`.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
	"github.com/kleister/kleister-api/pkg/config"
)

// schemaHost is where the schemas are published, the example files point at
// them and the URL is the $id of the schema.
const schemaHost = "https://dl.kleister.eu/schema/"

// schemaURL is the URL of the schema of the main configuration file.
const schemaURL = schemaHost + "config.schema.json"

var schemas = map[string]any{
	"config.schema.json": config.Config{},
	"auth.schema.json":   config.AuthConfig{},
}

func main() {
	root := flag.String("root", ".", "Root of the repository, the comments are read from there")
	out := flag.String("out", "config", "Output directory for schema files, relative to the root")
	check := flag.Bool("check", false, "Write nothing, fail when a generated file is not what the types generate")
	packaging := flag.String("packaging", "packaging/config", "Directory of the configuration files of the packages, with --example")
	examples := flag.Bool("example", false, "Generate the example files config.yml and config.json instead of the schema")
	flag.Parse()

	if err := os.Chdir(*root); err != nil {
		fail(err)
	}

	if !*check {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			fail(err)
		}
	}

	if *examples {
		example(*out, *packaging, *check)

		return
	}

	names := make([]string, 0, len(schemas))

	for name := range schemas {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		reflector := newReflector()

		schema := reflector.Reflect(schemas[name])

		if name == "config.schema.json" {
			allowEmptyDefault(schema, "", config.DefaultMap(config.Defaults()))
		}

		content, err := render(schema, schemaHost+name)

		if err != nil {
			fail(err)
		}

		dest := filepath.Join(*out, name)

		if *check {
			current, err := os.ReadFile(dest)

			if err != nil || string(current) != string(content)+"\n" {
				fmt.Fprintf(os.Stderr, "%s is stale, run `mise run schema:config`\n", dest)
				os.Exit(1)
			}

			continue
		}

		if err := os.WriteFile(dest, append(content, '\n'), 0o644); err != nil {
			fail(err)
		}

		fmt.Println("Generated:", dest)
	}
}

// newReflector reads the types of pkg/config with their doc comments.
func newReflector() *jsonschema.Reflector {
	reflector := &jsonschema.Reflector{
		FieldNameTag:               "mapstructure",
		RequiredFromJSONSchemaTags: true,
		DoNotReference:             true,
		// viper reads a duration from text like 30s, 5m or 24h.
		Mapper: func(t reflect.Type) *jsonschema.Schema {
			if t == reflect.TypeOf(time.Duration(0)) {
				return &jsonschema.Schema{Type: "string", Description: "A duration like 30s, 5m or 24h."}
			}

			return nil
		},
	}

	// The module path comes from the package of the types, so that the
	// descriptions are found whatever the module is called.
	module := strings.TrimSuffix(reflect.TypeOf(config.Config{}).PkgPath(), "/pkg/config")

	if err := reflector.AddGoComments(
		module,
		"./pkg/config",
	); err != nil {
		fail(err)
	}

	return reflector
}

// allowEmptyDefault adds the empty string to an enumeration whose default is
// empty, it means "not set" and is what the example files hold.
func allowEmptyDefault(schema *jsonschema.Schema, prefix string, defaults map[string]any) {
	if schema.Properties == nil {
		return
	}

	for pair := schema.Properties.Oldest(); pair != nil; pair = pair.Next() {
		key := pair.Key

		if prefix != "" {
			key = prefix + "." + pair.Key
		}

		if value, ok := defaults[key]; ok && value == "" && len(pair.Value.Enum) > 0 {
			pair.Value.Enum = append(pair.Value.Enum, "")
		}

		allowEmptyDefault(pair.Value, key, defaults)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// render writes the schema. A key that is empty in the example files is `~`
// (null), which means unset, so every value may be null too.
func render(schema *jsonschema.Schema, id string) ([]byte, error) {
	raw, err := json.Marshal(schema)

	if err != nil {
		return nil, err
	}

	var document any

	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}

	allowNull(document)
	allowSchemaKey(document)

	if root, ok := document.(map[string]any); ok {
		root["$id"] = id
	}

	return json.MarshalIndent(document, "", "  ")
}

func allowNull(node any) {
	switch value := node.(type) {
	case map[string]any:
		if kind, ok := value["type"].(string); ok && (kind != "object" || value["properties"] == nil) {
			value["type"] = []any{kind, "null"}

			if enum, ok := value["enum"].([]any); ok {
				value["enum"] = append(enum, nil)
			}
		}

		for _, child := range value {
			allowNull(child)
		}
	case []any:
		for _, child := range value {
			allowNull(child)
		}
	}
}

// allowSchemaKey lets the example files point at the schema with a `$schema`
// key, which the loader ignores.
func allowSchemaKey(document any) {
	root, ok := document.(map[string]any)

	if !ok {
		return
	}

	properties, ok := root["properties"].(map[string]any)

	if !ok {
		return
	}

	properties["$schema"] = map[string]any{
		"type":        "string",
		"description": "URL or path of this schema, for editors.",
	}
}
