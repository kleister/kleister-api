package upload

import (
	"context"
	"os"
	"testing"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestFileUploadCheck(t *testing.T) {
	dir := t.TempDir()

	handler, err := NewFileUpload(config.Upload{Path: dir})
	require.NoError(t, err)
	t.Cleanup(func() { _ = handler.Close() })

	require.NoError(t, handler.Check(context.Background()))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries, "the check must not leave anything behind")

	require.NoError(t, os.RemoveAll(dir))
	require.Error(t, handler.Check(context.Background()))
}
