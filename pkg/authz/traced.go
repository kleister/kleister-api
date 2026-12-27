package authz

import (
	"context"
	"strings"

	"github.com/kleister/kleister-api/pkg/tracing"
	"go.opentelemetry.io/otel/attribute"
)

// traced wraps a Checker so that its calls show up as spans of the request
// they belong to. The spans name the relation and the type of the object and
// carry no ids, a trace is no place for the identity of a user.
type traced struct {
	Checker
}

// objectType is the type of an object like "project:123".
func objectType(object string) string {
	kind, _, _ := strings.Cut(object, ":")

	return kind
}

func (t traced) Check(ctx context.Context, subject, relation, object string) (bool, error) {
	ctx, span := tracing.Start(
		ctx,
		"authz check",
		attribute.String("authz.relation", relation),
		attribute.String("authz.object_type", objectType(object)),
	)
	defer span.End()

	allowed, err := t.Checker.Check(ctx, subject, relation, object)

	tracing.Fail(span, err)

	if err == nil {
		span.SetAttributes(attribute.Bool("authz.allowed", allowed))
	}

	return allowed, err
}

func (t traced) Write(ctx context.Context, tuples ...TupleKey) error {
	ctx, span := tracing.Start(
		ctx,
		"authz write",
		attribute.Int("authz.tuples", len(tuples)),
	)
	defer span.End()

	err := t.Checker.Write(ctx, tuples...)

	tracing.Fail(span, err)

	return err
}

func (t traced) Delete(ctx context.Context, tuples ...TupleKey) error {
	ctx, span := tracing.Start(
		ctx,
		"authz delete",
		attribute.Int("authz.tuples", len(tuples)),
	)
	defer span.End()

	err := t.Checker.Delete(ctx, tuples...)

	tracing.Fail(span, err)

	return err
}

func (t traced) Read(ctx context.Context, object string, relations ...string) ([]TupleKey, error) {
	ctx, span := tracing.Start(
		ctx,
		"authz read",
		attribute.String("authz.object_type", objectType(object)),
	)
	defer span.End()

	result, err := t.Checker.Read(ctx, object, relations...)

	tracing.Fail(span, err)

	return result, err
}

func (t traced) ListObjects(ctx context.Context, subject, relation, kind string) ([]string, error) {
	ctx, span := tracing.Start(
		ctx,
		"authz list objects",
		attribute.String("authz.relation", relation),
		attribute.String("authz.object_type", kind),
	)
	defer span.End()

	result, err := t.Checker.ListObjects(ctx, subject, relation, kind)

	tracing.Fail(span, err)

	return result, err
}

func (t traced) ReadByUser(ctx context.Context, subject, kind string, relations ...string) ([]TupleKey, error) {
	ctx, span := tracing.Start(
		ctx,
		"authz read by user",
		attribute.String("authz.object_type", kind),
	)
	defer span.End()

	result, err := t.Checker.ReadByUser(ctx, subject, kind, relations...)

	tracing.Fail(span, err)

	return result, err
}
