package store

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPostgresDSN(t *testing.T) {
	meta := url.Values{"sslmode": []string{"disable"}}

	require.Equal(t,
		"postgres://kleister:kleister@postgres:5432/kleister?sslmode=disable",
		postgresDSN("kleister", "kleister", "postgres", "5432", "kleister", meta),
	)

	require.Equal(t,
		"postgres://kleister@db.example.com:5433/kleister?sslmode=disable",
		postgresDSN("kleister", "", "db.example.com", "5433", "kleister", meta),
		"no password",
	)

	require.Equal(t,
		"postgres://us%2Fer:p%40ss%3Aword%2F@postgres:5432/kleister?sslmode=disable",
		postgresDSN("us/er", "p@ss:word/", "postgres", "5432", "kleister", meta),
		"special characters of credentials are escaped",
	)

	require.Equal(t,
		"postgres://kleister:kleister@[::1]:5432/kleister?sslmode=disable",
		postgresDSN("kleister", "kleister", "::1", "5432", "kleister", meta),
		"IPv6 hosts",
	)
}
