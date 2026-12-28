package model

import (
	"github.com/oklog/ulid/v2"
)

// NewID generates the identifier for a new record: a ULID, which is unique,
// lexicographically sortable by creation time and, at 26 characters, safe to
// use in URLs and authorization objects.
func NewID() string {
	return ulid.Make().String()
}
