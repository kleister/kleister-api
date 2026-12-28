package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// MySQL and MariaDB reject a DROP INDEX without its table, the helper knows
// the difference, so no migration builds the statement itself.
func TestMigrationsDropIndexesThroughTheHelper(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)

	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || file == "dropindex.go" {
			continue
		}

		content, err := os.ReadFile(file)
		require.NoError(t, err)

		require.False(t, strings.Contains(string(content), "NewDropIndex"), "%s drops an index without dropIndex", file)
	}
}

// Every identifier is a ULID of 26 characters, a shorter column would cut it.
func TestMigrationsUseTheWidthOfAULID(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)

	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}

		content, err := os.ReadFile(file)
		require.NoError(t, err)

		require.False(t, strings.Contains(string(content), "varchar(20)"), "%s has an identifier that is too short for a ULID", file)
	}
}
