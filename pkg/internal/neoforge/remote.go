package neoforge

import (
	"errors"
	"log/slog"
)

var (
	// ErrSyncUnavailable defines the error of the versions definition is unavailable.
	ErrSyncUnavailable = errors.New("fabric version service is unavailable")
)

// FetchRemote is just a wrapper to get a syncable list of versions.
func FetchRemote() (Versions, error) {
	result, err := FromDefault()

	if err != nil {
		slog.Error(
			"Failed to sync versions",
			slog.Any("error", err),
			slog.String("service", "neoforge"),
			slog.String("method", "fetch"),
		)

		return nil, ErrSyncUnavailable
	}

	ByVersion(
		result.Versions,
	).Sort()

	return result.Versions, nil
}
