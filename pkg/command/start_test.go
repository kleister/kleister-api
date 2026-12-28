package command

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

// The router returns an error for a contract that cannot be loaded, the start
// command must end the process through common.Fail and never serve then.
func TestStartEndsThroughFailWhenTheRouterFails(t *testing.T) {
	content, err := os.ReadFile("start.go")
	require.NoError(t, err)

	pattern := regexp.MustCompile(`(?s)handler, err := router\.Server\(.*?\)\n\n\s+if err != nil \{\n\s+common\.Fail\(err, "Failed to set up the routes"\)`)
	require.Regexp(t, pattern, string(content))
}
