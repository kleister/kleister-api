package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/token"
	"github.com/kleister/kleister-api/pkg/validate"
)

var (
	// ErrTokenInvalid is returned for an access token that is unknown, revoked,
	// expired or belongs to an owner that is not active. The reasons are not
	// told apart, a caller learns nothing about what exists.
	ErrTokenInvalid = errors.New("invalid access token")
)

// lastUsedDebounce is how old the last use of a token has to be before it is
// written again, so reading with a token does not write on every request.
const lastUsedDebounce = 5 * time.Minute

// Tokens provides all database operations related to access tokens.
type Tokens struct {
	client *Store
}

// Create stores a new access token for the owner and returns the record
// together with the secret, which exists nowhere else and is never shown
// again. The caller decides about the expiry, a zero one means no expiry.
func (s *Tokens) Create(ctx context.Context, owner *model.User, name, scope string, expiresAt time.Time) (*model.UserToken, string, error) {
	if scope == "" {
		scope = model.UserTokenScopeWrite
	}

	errs := validate.Errors{}

	if err := validation.Validate(
		name,
		validation.Required,
		validation.Length(1, 255),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "name", Error: err})
	}

	if err := validation.Validate(
		scope,
		validation.In(model.UserTokenScopeRead, model.UserTokenScopeWrite),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "scope", Error: err})
	}

	if len(errs.Errors) > 0 {
		return nil, "", errs
	}

	kind := token.AccessPersonal

	if owner.Kind == model.UserKindService {
		kind = token.AccessService
	}

	secret, prefix, hash, err := token.NewAccess(kind)

	if err != nil {
		return nil, "", err
	}

	record := &model.UserToken{
		UserID: owner.ID,
		Kind:   model.UserTokenKindAccess,
		Token:  hash,
		Name:   name,
		Prefix: prefix,
		Scope:  scope,
	}

	if !expiresAt.IsZero() {
		utc := expiresAt.UTC()
		record.ExpiresAt = &utc
	}

	if _, err := s.client.handle.NewInsert().
		Model(record).
		Exec(ctx); err != nil {
		return nil, "", err
	}

	return record, secret, nil
}

// Issue creates an access token whose lifetime obeys the longest one the
// platform allows. A zero expiry gets that longest lifetime, one beyond it or
// in the past is a validation error of the field expires_at. The API and the
// command line create tokens through it.
func (s *Tokens) Issue(ctx context.Context, owner *model.User, name, scope string, expiresAt time.Time, maxLifetime time.Duration) (*model.UserToken, string, error) {
	now := time.Now()
	maximum := now.Add(maxLifetime)

	if expiresAt.IsZero() {
		expiresAt = maximum
	}

	if !expiresAt.After(now) {
		return nil, "", validate.Errors{Errors: []validate.Error{{Field: "expires_at", Error: errors.New("must be in the future")}}}
	}

	if expiresAt.After(maximum) {
		return nil, "", validate.Errors{Errors: []validate.Error{{Field: "expires_at", Error: errors.New("is later than the longest lifetime of a token")}}}
	}

	return s.Create(ctx, owner, name, scope, expiresAt)
}

// List returns the tokens of the owner that are not revoked, newest first.
// Neither the secret nor its hash leave the store.
func (s *Tokens) List(ctx context.Context, owner *model.User) ([]*model.UserToken, error) {
	records := make([]*model.UserToken, 0)

	if err := s.client.handle.NewSelect().
		Model(&records).
		Where("user_id = ? AND kind = ? AND revoked_at IS NULL", owner.ID, model.UserTokenKindAccess).
		Order("created_at DESC", "id DESC").
		Scan(ctx); err != nil {
		return nil, err
	}

	for _, record := range records {
		record.Token = ""
	}

	return records, nil
}

// Revoke ends a token of the owner at once. It is idempotent for a token that
// is already revoked, a token of somebody else is not found.
func (s *Tokens) Revoke(ctx context.Context, owner *model.User, id string) error {
	record := &model.UserToken{}

	if err := s.client.handle.NewSelect().
		Model(record).
		Where("id = ? AND user_id = ? AND kind = ?", id, owner.ID, model.UserTokenKindAccess).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTokenNotFound
		}

		return err
	}

	if record.RevokedAt != nil {
		return nil
	}

	if _, err := s.client.handle.NewUpdate().
		Model((*model.UserToken)(nil)).
		Set("revoked_at = ?", time.Now().UTC()).
		Where("id = ? AND revoked_at IS NULL", id).
		Exec(ctx); err != nil {
		return err
	}

	return nil
}

// RevokeAll revokes every token of a user, used when a user is removed from
// the platform in a way that keeps the row.
func (s *Tokens) RevokeAll(ctx context.Context, owner *model.User) error {
	_, err := s.client.handle.NewUpdate().
		Model((*model.UserToken)(nil)).
		Set("revoked_at = ?", time.Now().UTC()).
		Where("user_id = ? AND kind = ? AND revoked_at IS NULL", owner.ID, model.UserTokenKindAccess).
		Exec(ctx)

	return err
}

// Authenticate resolves the secret of an access token to the token and its
// owner. A token that is unknown, revoked, expired, or whose owner is
// inactive answers ErrTokenInvalid.
func (s *Tokens) Authenticate(ctx context.Context, secret string) (*model.UserToken, *model.User, error) {
	if err := token.ValidAccess(secret); err != nil {
		return nil, nil, ErrTokenInvalid
	}

	hash := token.HashAccess(secret)
	record := &model.UserToken{}

	if err := s.client.handle.NewSelect().
		Model(record).
		Where("token = ? AND kind = ?", hash, model.UserTokenKindAccess).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrTokenInvalid
		}

		return nil, nil, err
	}

	if !token.SameHash(record.Token, hash) {
		return nil, nil, ErrTokenInvalid
	}

	now := time.Now()

	if record.RevokedAt != nil || (record.ExpiresAt != nil && !record.ExpiresAt.After(now)) {
		return nil, nil, ErrTokenInvalid
	}

	owner, err := s.client.Auth.ByID(ctx, record.UserID)

	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			return nil, nil, ErrTokenInvalid
		}

		return nil, nil, err
	}

	if !owner.Active {
		return nil, nil, ErrTokenInvalid
	}

	if record.LastUsed == nil || now.Sub(*record.LastUsed) > lastUsedDebounce {
		used := now.UTC()

		// A failure here must not fail the request, the time is a hint.
		_, _ = s.client.handle.NewUpdate().
			Model((*model.UserToken)(nil)).
			Set("last_used_at = ?", used).
			Where("id = ?", record.ID).
			Exec(ctx)

		record.LastUsed = &used
	}

	record.Token = ""

	return record, owner, nil
}

// Cleanup removes the redirect tokens and the access tokens that are of no
// use any more, it is the periodic cleanup job.
func (s *Tokens) Cleanup(ctx context.Context) error {
	return s.CleanupAccessTokens(ctx)
}

// CleanupAccessTokens removes the tokens that expired or were revoked more
// than a week ago.
func (s *Tokens) CleanupAccessTokens(ctx context.Context) error {
	limit := time.Now().UTC().Add(-7 * 24 * time.Hour)

	if _, err := s.client.handle.NewDelete().
		Model((*model.UserToken)(nil)).
		Where("kind = ? AND ((revoked_at IS NOT NULL AND revoked_at < ?) OR (expires_at IS NOT NULL AND expires_at < ?))", model.UserTokenKindAccess, limit, limit).
		Exec(ctx); err != nil {
		return fmt.Errorf("failed to clean up access tokens: %w", err)
	}

	return nil
}
