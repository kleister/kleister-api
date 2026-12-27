package authz

import (
	"context"
	"fmt"
)

// Migrate copies every relationship tuple of from to to and returns how many
// it copied. Writing a tuple twice is harmless, so a copy that was
// interrupted can run again. It is a snapshot, not a live sync: tuples that
// are written to from afterwards are not copied.
func Migrate(ctx context.Context, from, to Checker) (int, error) {
	tuples, err := from.ReadAll(ctx)

	if err != nil {
		return 0, fmt.Errorf("failed to read authz tuples to migrate: %w", err)
	}

	// Write splits the tuples into requests the server accepts.
	if err := to.Write(ctx, tuples...); err != nil {
		return 0, fmt.Errorf("failed to write migrated authz tuples: %w", err)
	}

	return len(tuples), nil
}
