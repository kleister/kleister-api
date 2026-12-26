package config

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// ResolveSecrets replaces every secret setting (the fields tagged
// `secret:"true"`) that carries a file:// or base64:// reference by its
// content, with Value. Settings without a reference are left alone. It
// returns the file behind every file:// reference by key, so that a watcher
// can notice when a mounted secret is rotated.
func ResolveSecrets(c *Config) (map[string]string, error) {
	files := map[string]string{}

	var errs []string

	walk(reflect.ValueOf(c).Elem(), "", func(key string, field reflect.StructField, val reflect.Value) {
		if field.Tag.Get("secret") != "true" || val.Kind() != reflect.String {
			return
		}

		raw := val.String()

		resolved, err := Value(raw)

		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", key, err))
			return
		}

		if path, ok := strings.CutPrefix(raw, "file://"); ok {
			files[key] = path
		}

		val.SetString(resolved)
	})

	if len(errs) > 0 {
		return nil, fmt.Errorf("failed to resolve secrets: %s", strings.Join(errs, "; "))
	}

	return files, nil
}

// SecretKeys lists the dotted key of every setting tagged `secret:"true"`,
// sorted.
func SecretKeys() []string {
	var keys []string

	walk(reflect.ValueOf(Config{}), "", func(key string, field reflect.StructField, _ reflect.Value) {
		if field.Tag.Get("secret") == "true" {
			keys = append(keys, key)
		}
	})

	slices.Sort(keys)

	return keys
}
