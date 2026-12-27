package command

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/jeffry-luqman/zlog"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// One-shot commands (authz migrate, database status, ...) report their result
// with an info line, so the default configuration has to let it through.
func TestDefaultLevelLogsInfoLines(t *testing.T) {
	// An empty variable is ignored by viper, so the default applies even when
	// the environment of the developer sets another level.
	t.Setenv("KLEISTER_API_LOG_LEVEL", "")
	t.Setenv("KLEISTER_API_LOG_PRETTY", "true")
	t.Setenv("KLEISTER_API_LOG_COLOR", "false")

	previous := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(previous)
		logOut = os.Stdout
		zlog.Writer = nil
	})

	var out bytes.Buffer

	logOut = &out

	setupConfig()
	require.NoError(t, setupLogger())

	slog.Info("one-shot info line")
	slog.Debug("hidden debug line")

	assert.Contains(t, out.String(), "one-shot info line")
	assert.NotContains(t, out.String(), "\x1b[", "log.color=false strips the colors")
	assert.False(t, slog.Default().Enabled(context.Background(), slog.LevelDebug), "debug stays hidden")
}

// A change of the level in the configuration file reaches the running logger.
func TestApplyLoggingChangesTheLevelLive(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	applyLogging(config.Logs{Level: "error"})
	assert.False(t, slog.Default().Enabled(context.Background(), slog.LevelInfo))

	applyLogging(config.Logs{Level: "debug"})
	assert.True(t, slog.Default().Enabled(context.Background(), slog.LevelDebug))
}
