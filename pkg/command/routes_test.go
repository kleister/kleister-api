package command

import (
	"bytes"
	"encoding/json"
	"testing"

	v1 "github.com/kleister/kleister-api/pkg/api/v1"
	"github.com/stretchr/testify/require"
)

func contractOperations(t *testing.T) v1.Operations {
	t.Helper()

	spec, err := v1.GetSpec()
	require.NoError(t, err)

	operations, err := v1.LoadOperations(spec)
	require.NoError(t, err)

	return operations
}

func TestPrintRoutesTable(t *testing.T) {
	var out bytes.Buffer

	require.NoError(t, printRoutes(&out, contractOperations(t), "/api/v1", "table"))

	text := out.String()
	require.Contains(t, text, "METHOD")
	require.Contains(t, text, "/api/v1/packs/{pack_id}")
	require.Contains(t, text, "ShowPack")
	require.Contains(t, text, "user pack:{pack_id}")
	require.Contains(t, text, "ShowAuthConfig")
	require.Contains(t, text, "public")
	require.Contains(t, text, "admin platform:kleister")
}

func TestPrintRoutesJSONCoversTheContract(t *testing.T) {
	operations := contractOperations(t)

	var out bytes.Buffer

	require.NoError(t, printRoutes(&out, operations, "/kleister/api/v1", "json"))

	var routes []map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &routes))
	require.Len(t, routes, len(operations))
	require.NotEmpty(t, routes[0]["authentication"])
	require.Contains(t, routes[0]["path"], "/kleister/api/v1/")
}

func TestPrintRoutesRefusesUnknownFormat(t *testing.T) {
	require.Error(t, printRoutes(&bytes.Buffer{}, contractOperations(t), "/api/v1", "yaml"))
}
