package store

import (
	"testing"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestMariaDBTimesAreUTCByDefault(t *testing.T) {
	for _, driver := range []string{"mysql", "mariadb"} {
		storage, err := NewStore(config.Database{Driver: driver, Address: "db", Username: "u", Name: "n"}, config.Scim{}, config.Encrypt{}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, "UTC", storage.meta.Get("loc"), driver)

		storage, err = NewStore(config.Database{Driver: driver, Address: "db", Username: "u", Name: "n", Options: map[string]string{"loc": "Europe/Berlin"}}, config.Scim{}, config.Encrypt{}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, "Europe/Berlin", storage.meta.Get("loc"), driver)
	}
}
