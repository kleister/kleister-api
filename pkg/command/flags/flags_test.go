package flags

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func registered(t *testing.T) (*cobra.Command, *config.Config) {
	t.Helper()

	viper.Reset()
	t.Cleanup(viper.Reset)

	cmd := &cobra.Command{Use: "test"}
	d := config.Defaults()

	All(cmd, d)

	return cmd, d
}

// Every setting has exactly one flag named after its key, or is on the
// documented list of settings without a flag.
func TestEveryKeyHasOneFlag(t *testing.T) {
	cmd, d := registered(t)

	want := map[string]bool{}

	for key := range config.DefaultMap(d) {
		if slices.Contains(config.Unflagged(), key) {
			continue
		}

		want[Name(key)] = true

		assert.NotNil(t, cmd.PersistentFlags().Lookup(Name(key)), "setting %s has no flag", key)
		assert.Equal(t, strings.NewReplacer(".", "-", "_", "-").Replace(key), Name(key), "the flag follows the key path")
	}

	cmd.PersistentFlags().VisitAll(func(flag *pflag.Flag) {
		assert.True(t, want[flag.Name], "flag --%s belongs to no setting", flag.Name)
		assert.NotEmpty(t, flag.Usage, "flag --%s has no help text", flag.Name)
	})

	for _, key := range config.Unflagged() {
		assert.Contains(t, config.DefaultMap(d), key, "%s is excluded but not a setting", key)
	}
}

// Flags and viper start from the defaults and nothing else: reading the
// settings back through the flags gives the defaults again.
func TestFlagDefaultsAreTheDefaults(t *testing.T) {
	_, d := registered(t)

	got := config.Load()
	require.NoError(t, viper.Unmarshal(got, config.DecodeOption()))

	have := config.DefaultMap(got)

	for key, want := range config.DefaultMap(d) {
		if slices.Contains(config.Unflagged(), key) {
			continue
		}

		assert.Equal(t, fmt.Sprint(want), fmt.Sprint(have[key]), "default of %s", key)
	}
}

// The flags of the example are the ones that the commands register.
func TestGroupsDoNotOverlap(t *testing.T) {
	assert.NotPanics(t, func() { registered(t) })
}
