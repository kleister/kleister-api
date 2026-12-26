package config

import (
	"reflect"
	"slices"
	"strings"
)

// walk calls fn for every leaf of a configuration struct with its dotted key,
// a leaf being anything that is not a struct: scalars, slices and maps. The
// key is built from the mapstructure tags, so it is the name used in files,
// flags and the environment alike.
func walk(val reflect.Value, prefix string, fn func(key string, field reflect.StructField, val reflect.Value)) {
	typ := val.Type()

	for i := range typ.NumField() {
		field := typ.Field(i)

		name, opts, _ := strings.Cut(field.Tag.Get("mapstructure"), ",")

		if !field.IsExported() {
			continue
		}

		// An embedded struct tagged squash adds its settings to the level
		// of its parent, this is how a project extends a shared section.
		if field.Anonymous && name == "" && strings.Contains(opts, "squash") {
			walk(val.Field(i), prefix, fn)
			continue
		}

		if name == "" || name == "-" {
			continue
		}

		key := name

		if prefix != "" {
			key = prefix + "." + name
		}

		if field.Type.Kind() == reflect.Struct {
			walk(val.Field(i), key, fn)
			continue
		}

		fn(key, field, val.Field(i))
	}
}

// Keys lists the dotted key of every setting of the configuration, sorted.
func Keys() []string {
	var keys []string

	walk(reflect.ValueOf(Config{}), "", func(key string, _ reflect.StructField, _ reflect.Value) {
		keys = append(keys, key)
	})

	slices.Sort(keys)

	return keys
}

// flatten returns every setting by its dotted key.
func flatten(c *Config) map[string]any {
	result := map[string]any{}

	walk(reflect.ValueOf(c).Elem(), "", func(key string, _ reflect.StructField, val reflect.Value) {
		result[key] = val.Interface()
	})

	return result
}
