package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
	"github.com/kleister/kleister-api/pkg/config"
	"go.yaml.in/yaml/v4"
)

// node is one section or setting of an example file.
type node struct {
	name     string
	comment  string
	value    any
	children []*node
	section  bool
	// enum lists the values of a setting with a closed set.
	enum []string
}

// example writes the example files config.yml and config.json from the
// defaults and the types.
func example(out, packaging string, check bool) {
	schema := newReflector().Reflect(config.Config{})
	defaults := config.DefaultMap(config.Defaults())
	tree := build(schema, "", defaults)

	files := map[string][]byte{
		filepath.Join(out, "config.yml"):  []byte(renderYAML(tree, true)),
		filepath.Join(out, "config.json"): []byte(renderJSON(tree)),
	}

	// The files of the packages carry the same keys with the values a package
	// needs and only the hints of the settings with a closed set of values.
	if packaging != "" {
		for name, profile := range packagingProfiles() {
			values := maps.Clone(defaults)
			maps.Copy(values, profile.values)

			files[filepath.Join(packaging, name)] = []byte(renderYAML(only(build(schema, "", values), profile.sections), false))
		}
	}

	names := make([]string, 0, len(files))

	for name := range files {
		names = append(names, name)
	}

	slices.Sort(names)

	for _, name := range names {
		write(name, files[name], check)
	}
}

// profile is a file of the packages: the sections it holds and the values that
// differ from the defaults.
type profile struct {
	sections []string
	values   map[string]any
}

// only keeps the sections of a tree that are listed, nil keeps all.
func only(tree []*node, sections []string) []*node {
	if sections == nil {
		return tree
	}

	var kept []*node

	for _, item := range tree {
		if slices.Contains(sections, item.name) {
			kept = append(kept, item)
		}
	}

	return kept
}

func write(dest string, content []byte, check bool) {
	if check {
		current, err := os.ReadFile(dest)

		if err != nil || !bytes.Equal(current, content) {
			fmt.Fprintf(os.Stderr, "%s is stale, run `mise run schema`\n", dest)
			os.Exit(1)
		}

		return
	}

	if err := os.WriteFile(dest, content, 0o644); err != nil {
		fail(err)
	}

	fmt.Println("Generated:", dest)
}

// build turns the schema into the tree of an example file: every property in
// the order of the types, the value from the defaults.
func build(schema *jsonschema.Schema, prefix string, defaults map[string]any) []*node {
	var nodes []*node

	if schema.Properties == nil {
		return nodes
	}

	for pair := schema.Properties.Oldest(); pair != nil; pair = pair.Next() {
		key := pair.Key

		if prefix != "" {
			key = prefix + "." + pair.Key
		}

		prop := pair.Value

		item := &node{
			name:    pair.Key,
			comment: strings.Join(strings.Fields(prop.Description), " "),
		}

		if prop.Type == "object" && prop.Properties != nil && prop.Properties.Len() > 0 {
			item.section = true
			item.children = build(prop, key, defaults)
			nodes = append(nodes, item)

			continue
		}

		item.value = defaults[key]

		// A default that is generated at random has no value to show.
		if slices.Contains(config.GeneratedKeys(), key) {
			item.value = nil
		}

		enum := prop.Enum

		if len(enum) == 0 && prop.Items != nil {
			enum = prop.Items.Enum
		}

		for _, value := range enum {
			item.enum = append(item.enum, fmt.Sprint(value))
		}

		nodes = append(nodes, item)
	}

	return nodes
}

// renderYAML writes a document that starts with the schema reference and ends
// with the document end marker (...); docs adds the description of every setting.
func renderYAML(tree []*node, docs bool) string {
	var buf strings.Builder

	buf.WriteString("---\n# yaml-language-server: $schema=" + schemaURL + "\n\n")

	for i, item := range tree {
		if i > 0 {
			buf.WriteString("\n")
		}

		writeYAML(&buf, item, 0, docs)
	}

	buf.WriteString("\n...\n")

	return buf.String()
}

func writeYAML(buf *strings.Builder, item *node, depth int, docs bool) {
	indent := strings.Repeat("  ", depth)

	if docs && item.comment != "" {
		buf.WriteString(indent + "# " + item.comment + "\n")
	}

	if item.section {
		buf.WriteString(indent + item.name + ":\n")

		for _, child := range item.children {
			writeYAML(buf, child, depth+1, docs)
		}

		return
	}

	var lines []string

	if value := shown(item.value); value == nil {
		lines = []string{item.name + ": ~"}
	} else {
		var raw bytes.Buffer

		encoder := yaml.NewEncoder(&raw)
		encoder.SetIndent(2)

		if err := encoder.Encode(map[string]any{item.name: value}); err != nil {
			fail(err)
		}

		lines = strings.Split(strings.TrimRight(raw.String(), "\n"), "\n")
	}

	if len(item.enum) > 0 {
		lines[0] += " # " + strings.Join(item.enum, "|")
	}

	for _, line := range lines {
		buf.WriteString(indent + line + "\n")
	}
}

func renderJSON(tree []*node) string {
	var buf strings.Builder

	buf.WriteString("{\n")
	buf.WriteString(`  "$schema": ` + quote(schemaURL))

	for _, item := range tree {
		buf.WriteString(",\n")
		writeJSON(&buf, item, 1)
	}

	buf.WriteString("\n}\n")

	return buf.String()
}

func writeJSON(buf *strings.Builder, item *node, depth int) {
	indent := strings.Repeat("  ", depth)

	if item.section {
		buf.WriteString(indent + quote(item.name) + ": {\n")

		for i, child := range item.children {
			if i > 0 {
				buf.WriteString(",\n")
			}

			writeJSON(buf, child, depth+1)
		}

		buf.WriteString("\n" + indent + "}")

		return
	}

	raw, err := json.MarshalIndent(shown(item.value), indent, "  ")

	if err != nil {
		fail(err)
	}

	buf.WriteString(indent + quote(item.name) + ": " + string(raw))
}

func quote(text string) string {
	raw, _ := json.Marshal(text)

	return string(raw)
}

// empty tells whether a default is shown as unset: ~ in YAML, null in JSON.
func empty(value any) bool {
	if value == nil || value == "" {
		return true
	}

	rv := reflect.ValueOf(value)

	switch rv.Kind() {
	case reflect.Slice, reflect.Map:
		return rv.Len() == 0
	}

	return false
}

// shown is the value of a setting as it is written to the files: nil for
// everything that is empty, durations as text.
func shown(value any) any {
	if empty(value) {
		return nil
	}

	return plain(value)
}

func plain(value any) any {
	if d, ok := value.(time.Duration); ok {
		return duration(d)
	}

	rv := reflect.ValueOf(value)

	switch rv.Kind() {
	case reflect.Slice:
		items := make([]any, 0, rv.Len())

		for i := range rv.Len() {
			items = append(items, plain(rv.Index(i).Interface()))
		}

		return items
	case reflect.Map:
		result := map[string]any{}

		for _, k := range rv.MapKeys() {
			result[fmt.Sprint(k.Interface())] = plain(rv.MapIndex(k).Interface())
		}

		return result
	}

	return value
}

// duration formats a duration the way a person writes it: 12h, 30m, 15s.
func duration(d time.Duration) string {
	switch {
	case d == 0:
		return "0s"
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	}

	return d.String()
}
