package authz

import (
	"io/fs"
	"regexp"
	"testing"

	"github.com/openfga/openfga/assets"
	"github.com/stretchr/testify/require"
)

// TestMySQLMigrationsSuitMariaDB fails after an update of OpenFGA when a
// patch no longer finds its statement, or when a migration brings the
// statement back that MariaDB refuses: it has no LOCK clause on DROP INDEX.
func TestMySQLMigrationsSuitMariaDB(t *testing.T) {
	refused := regexp.MustCompile(`(?i)\bDROP\s+INDEX\s+\S+\s+ON\s+\S+\s+(LOCK|ALGORITHM)\b`)

	files, err := mysqlMigrations()
	require.NoError(t, err)

	entries, err := fs.ReadDir(files, ".")
	require.NoError(t, err)
	require.NotEmpty(t, entries)

	upstream, err := fs.ReadDir(assets.EmbedMigrations, assets.MySQLMigrationDir)
	require.NoError(t, err)
	require.Len(t, entries, len(upstream))

	for _, entry := range entries {
		content, err := fs.ReadFile(files, entry.Name())
		require.NoError(t, err)
		require.NotRegexp(t, refused, string(content), entry.Name())

		info, err := fs.Stat(files, entry.Name())
		require.NoError(t, err)
		require.Equal(t, int64(len(content)), info.Size(), entry.Name())
	}

	patched, err := fs.ReadFile(files, "007_collate_object_id.sql")
	require.NoError(t, err)
	require.Contains(t, string(patched), "ALTER TABLE tuple DROP INDEX idx_reverse_lookup_user, LOCK = NONE;")
	require.Contains(t, string(patched), "ALTER TABLE tuple DROP INDEX idx_user_lookup, LOCK = NONE;")
}

// TestMySQLPatchMustApply keeps a patch from being skipped silently.
func TestMySQLPatchMustApply(t *testing.T) {
	saved := mysqlPatches

	t.Cleanup(func() { mysqlPatches = saved })

	mysqlPatches = []mysqlPatch{{
		file: "007_collate_object_id.sql",
		old:  "DROP INDEX idx_gone ON tuple LOCK = NONE;",
		new:  "ALTER TABLE tuple DROP INDEX idx_gone, LOCK = NONE;",
	}}

	_, err := mysqlMigrations()
	require.ErrorContains(t, err, "found 0 times")
}
