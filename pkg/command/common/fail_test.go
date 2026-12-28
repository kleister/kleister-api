package common

import (
	"bytes"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFailLogsAndExitsWithAFailure(t *testing.T) {
	var (
		buffer bytes.Buffer
		code   = -1
	)

	previousLogger, previousExit := slog.Default(), exit

	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
		exit = previousExit
	})

	slog.SetDefault(slog.New(slog.NewTextHandler(&buffer, nil)))
	exit = func(status int) { code = status }

	Fail(errors.New("broken rule"), "Failed to set up the routes")

	require.Equal(t, 1, code)
	require.Contains(t, buffer.String(), "Failed to set up the routes")
	require.Contains(t, buffer.String(), "broken rule")
}
