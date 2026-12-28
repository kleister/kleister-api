package common

import (
	"log/slog"
	"os"
)

// exit ends the process, a variable so that a test can observe it.
var exit = os.Exit

// Fail logs the error of a one-shot command and exits with a failure.
func Fail(err error, msg string) {
	slog.Error(
		msg,
		slog.Any("error", err),
	)

	exit(1)
}
