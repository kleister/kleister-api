package dex

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The storage of Dex is our own, so neither its SQL storages nor the SQLite
// driver that needs CGO may end up in a binary, with or without CGO.
func TestNoCGODriverInTheBinaries(t *testing.T) {
	for _, cgo := range []string{"0", "1"} {
		cmd := exec.Command("go", "list", "-deps", "github.com/kleister/kleister-api/cmd/...")
		cmd.Env = append(os.Environ(), "CGO_ENABLED="+cgo)

		out, err := cmd.Output()
		require.NoError(t, err, "CGO_ENABLED="+cgo)

		for _, pkg := range strings.Fields(string(out)) {
			for _, banned := range []string{
				"github.com/mattn/go-sqlite3",
				"github.com/dexidp/dex/storage/sql",
				"github.com/dexidp/dex/storage/ent",
			} {
				require.False(t, strings.HasPrefix(pkg, banned), "CGO_ENABLED=%s pulls in %s", cgo, pkg)
			}
		}
	}
}
