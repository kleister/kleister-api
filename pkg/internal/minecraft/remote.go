package minecraft

import (
	"errors"
	"log/slog"

	"github.com/kleister/go-minecraft/version"
)

var (
	// ErrSyncUnavailable defines the error of the versions definition is unavailable.
	ErrSyncUnavailable = errors.New("fabric version service is unavailable")
)

// FetchRemote is just a wrapper to get a syncable list of versions.
func FetchRemote() (version.Versions, error) {
	result, err := version.FromDefault()

	if err != nil {
		slog.Error(
			"Failed to fetch versions",
			slog.Any("error", err),
			slog.String("service", "minecraft"),
			slog.String("method", "fetch"),
		)

		return nil, ErrSyncUnavailable
	}

	version.ByVersion(
		result.Releases,
	).Sort()

	return result.Releases.Filter(
		&version.Filter{
			Version: ">=1.7.10",
		},
	), nil
}
