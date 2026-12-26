// Package flags registers the command line flags of the configuration: one
// function per section, composed by the commands that need the section. The
// defaults come from config.Defaults, never from this package, and every flag
// is bound to its key in viper.
package flags

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Name returns the name of the flag of a configuration key: the key with
// dashes instead of dots and underscores, server.addr is --server-addr.
func Name(key string) string {
	return strings.NewReplacer(".", "-", "_", "-").Replace(key)
}

// ConfigFile registers the flag for the path of the config file, which is not
// a setting of the file itself.
func ConfigFile(cmd *cobra.Command) {
	cmd.PersistentFlags().String("config-file", "", "Path to optional config file")
	_ = viper.BindPFlag("config.file", cmd.PersistentFlags().Lookup("config-file"))
}

// register adds a persistent flag to the command for every setting of the
// defaults below the prefix, with the text of the key as help, and binds it to
// the key. Settings without a flag (config.Unflagged) and flags that exist
// already are left alone.
func register(cmd *cobra.Command, d *config.Config, prefix string, texts map[string]string) {
	settings := config.DefaultMap(d)
	keys := make([]string, 0, len(settings))

	for key := range settings {
		if key == prefix || strings.HasPrefix(key, prefix+".") {
			keys = append(keys, key)
		}
	}

	slices.Sort(keys)

	flags := cmd.PersistentFlags()

	for _, key := range keys {
		name := Name(key)

		if slices.Contains(config.Unflagged(), key) || flags.Lookup(name) != nil {
			continue
		}

		usage := texts[key]

		switch val := settings[key].(type) {
		case string:
			flags.String(name, val, usage)
		case bool:
			flags.Bool(name, val, usage)
		case int:
			flags.Int(name, val, usage)
		case float64:
			flags.Float64(name, val, usage)
		case time.Duration:
			flags.Duration(name, val, usage)
		case []string:
			flags.StringSlice(name, val, usage)
		case map[string]string:
			flags.StringToString(name, val, usage)
		default:
			panic(fmt.Sprintf("flags: no flag type for %s (%T)", key, val))
		}

		_ = viper.BindPFlag(key, flags.Lookup(name))
	}
}
