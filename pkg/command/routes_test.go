package command

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	v1 "github.com/kleister/kleister-api/pkg/api/v1"
	"github.com/stretchr/testify/require"
)

func TestWriteRoutes(t *testing.T) {
	routes, err := v1.Routes()
	require.NoError(t, err)

	var table bytes.Buffer

	require.NoError(t, writeRoutes(&table, "table", "/", routes))
	require.Contains(t, table.String(), "METHOD")
	require.Contains(t, table.String(), "/api/v1/auth/providers")
	require.Contains(t, table.String(), "public")
	require.Contains(t, table.String(), "admin pack:{pack_id}")
	require.Contains(t, table.String(), "admin platform:kleister")
	require.Len(t, strings.Split(strings.TrimSpace(table.String()), "\n"), len(routes)+1)

	var out bytes.Buffer

	require.NoError(t, writeRoutes(&out, "json", "/kleister", routes))

	rows := []routeRow{}
	require.NoError(t, json.Unmarshal(out.Bytes(), &rows))
	require.Len(t, rows, len(routes))
	require.True(t, strings.HasPrefix(rows[0].Path, "/kleister/api/v1/"))

	require.Error(t, writeRoutes(&out, "yaml", "/", routes))
}
