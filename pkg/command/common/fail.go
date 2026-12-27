package common

import (
	"log/slog"
	"os"
)

// Fail logs the error of a one-shot command and exits with a failure.
func Fail(err error, msg string) {
	slog.Error(
		msg,
		slog.Any("error", err),
	)

	os.Exit(1)
}
