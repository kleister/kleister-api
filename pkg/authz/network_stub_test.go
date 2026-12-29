//go:build !authz

package authz

import (
	"testing"

	"github.com/kleister/kleister-api/pkg/config"
)

// networkConfig is the datastore of a server only with the build tag authz
// (`task be:test:authz`), without it the tests use a SQLite file.
func networkConfig(_ *testing.T) (config.Authz, bool) {
	return config.Authz{}, false
}
