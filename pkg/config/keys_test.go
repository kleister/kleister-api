package config

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeys(t *testing.T) {
	keys := Keys()

	assert.Contains(t, keys, "database.password")
	assert.Contains(t, keys, "auth.dex.storage.address")
	assert.Contains(t, keys, "queue.embedded.path")
	assert.Equal(t, len(keys), len(slices.Compact(slices.Clone(keys))), "keys are unique")
}

func TestKeysAreClassifiedOnce(t *testing.T) {
	all := Keys()
	hot := HotKeys()
	restart := RestartKeys()

	assert.Equal(t, len(hot), len(slices.Compact(slices.Sorted(slices.Values(hot)))), "a hot key is listed twice")

	for _, key := range hot {
		assert.Contains(t, all, key, "hot key %s is not a configuration key", key)
		assert.NotContains(t, restart, key)
	}

	for _, key := range restart {
		assert.NotContains(t, hot, key)
	}

	assert.Len(t, restart, len(all)-len(hot))
}

// TestChartHotKeysMatch keeps the list of the chart, which decides what rolls
// the pods, equal to what the process applies live.
func TestChartHotKeysMatch(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "chart", "templates", "_project.tpl"))
	require.NoError(t, err)

	block := regexp.MustCompile(`(?s)define "kleister-api\.project\.hot" -}}(.*?)\{\{- end -}}`).FindSubmatch(content)
	require.NotNil(t, block, "kleister-api.project.hot is missing in _project.tpl")

	var listed []string

	for _, match := range regexp.MustCompile(`"([a-z0-9_.]+)"`).FindAllSubmatch(block[1], -1) {
		listed = append(listed, string(match[1]))
	}

	slices.Sort(listed)

	want := HotKeys()
	slices.Sort(want)

	assert.Equal(t, want, listed)
}
