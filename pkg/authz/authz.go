// Package authz provides the authorization abstraction on top of OpenFGA
// relationship tuples, backed either by an embedded in-process engine or by
// an external OpenFGA service.
package authz

//go:generate mockgen -source authz.go -destination mock.go -package authz

import (
	"context"
	"errors"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
)

// TupleKey defines a relationship tuple between a subject and an object.
type TupleKey struct {
	// Object is the target of the relation, e.g. "<type>:01ABC".
	Object string

	// Relation is the relation name, e.g. "owner", "admin", "user" or
	// "parent".
	Relation string

	// Subject is the principal holding the relation, e.g. "user:01ABC" or
	// "group:01ABC#user".
	Subject string

	// CreatedAt is populated by Read and reflects when the tuple was
	// written. It is ignored by Write and Delete.
	CreatedAt time.Time
}

// ErrUndecidable marks a failure of the authorization backend that left a
// question open. A request that depends on it is refused with 503 and never
// answered as if the answer was no.
var ErrUndecidable = errors.New("authorization could not be decided")

// Checker provides the authorization operations used across the API and
// store layers. It is implemented both by an embedded, in-process OpenFGA
// server (for single-binary deployments) and by a client talking to an
// external OpenFGA service (for larger deployments).
type Checker interface {
	// Check reports whether the subject has the given relation on the object.
	Check(ctx context.Context, subject, relation, object string) (bool, error)

	// Write creates the given tuples. It is idempotent: writing a tuple that
	// already exists is not an error.
	Write(ctx context.Context, tuples ...TupleKey) error

	// Delete removes the given tuples. It is idempotent: deleting a tuple
	// that doesn't exist is not an error.
	Delete(ctx context.Context, tuples ...TupleKey) error

	// Read returns the direct tuples assigned to the given object, optionally
	// filtered to the given relations.
	Read(ctx context.Context, object string, relations ...string) ([]TupleKey, error)

	// ListObjects returns the objects of the given type on which the subject
	// holds the given relation, directly or through group membership.
	ListObjects(ctx context.Context, subject, relation, objectType string) ([]string, error)

	// ReadByUser returns the direct tuples held by the given subject across
	// all objects of the given type, optionally filtered to the given
	// relations. It is the reverse of Read (which is keyed by object).
	ReadByUser(ctx context.Context, subject, objectType string, relations ...string) ([]TupleKey, error)

	// ReadAll returns every tuple in the store, unfiltered by object, subject
	// or relation. It exists to support one-off migration between backends
	// (see the `authz migrate` command) and isn't used on any request path.
	ReadAll(ctx context.Context) ([]TupleKey, error)

	// Ready reports whether the checker is ready to serve requests.
	Ready(ctx context.Context) error

	// Close releases any resources held by the checker.
	Close() error
}

// New creates a Checker based on the given configuration. Mode selects the
// embedded engine or a standalone OpenFGA service (external), Driver selects
// the database engine of the embedded one (sqlite3, mysql, mariadb, postgres,
// postgresql, the same names config.Database accepts).
//
// An embedded engine applies the migrations of its datastore and writes its
// store and model when it is created. WithoutMigrations turns that off for a
// server whose migrations run in a job: it waits for the datastore, the store
// and the model instead, and fails when the time is over.
func New(cfg config.Authz, opts ...Option) (Checker, error) {
	var o options

	for _, opt := range opts {
		opt(&o)
	}

	var (
		checker Checker
		err     error
	)

	if cfg.IsExternal() {
		checker, err = newExternal(cfg)
	} else {
		checker, err = newEmbedded(cfg, o)
	}

	if err != nil {
		return nil, err
	}

	return traced{Checker: checker}, nil
}

// maxTuplesPerWrite is the per-request limit of tuple writes and deletes the
// authorization server applies by default; larger batches are split into
// several requests (each one atomic, the batch as a whole is not).
const maxTuplesPerWrite = 100

// uniqueTuples drops repeated tuples while keeping the order, since the
// authorization server rejects a request that names the same tuple twice even
// though writing an already stored tuple is fine.
func uniqueTuples(tuples []TupleKey) []TupleKey {
	seen := make(map[TupleKey]struct{}, len(tuples))
	out := make([]TupleKey, 0, len(tuples))

	for _, tuple := range tuples {
		key := TupleKey{
			Object:   tuple.Object,
			Relation: tuple.Relation,
			Subject:  tuple.Subject,
		}

		if _, ok := seen[key]; ok {
			continue
		}

		seen[key] = struct{}{}
		out = append(out, key)
	}

	return out
}

// batches splits tuples into chunks the authorization server accepts in one
// request, after removing duplicates.
func batches(tuples []TupleKey) [][]TupleKey {
	tuples = uniqueTuples(tuples)

	out := make([][]TupleKey, 0, len(tuples)/maxTuplesPerWrite+1)

	for i := 0; i < len(tuples); i += maxTuplesPerWrite {
		out = append(out, tuples[i:min(i+maxTuplesPerWrite, len(tuples))])
	}

	return out
}

type options struct {
	wait time.Duration
}

// Option changes how New creates a Checker.
type Option func(*options)

// WithoutMigrations makes an embedded engine leave its datastore alone and
// wait up to the given time until the migrations were applied elsewhere, see
// the database migrate command. It has no effect on an external engine.
func WithoutMigrations(wait time.Duration) Option {
	return func(o *options) {
		o.wait = wait
	}
}
