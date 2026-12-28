package store

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/token"
	"github.com/kleister/kleister-api/pkg/validate"
	"github.com/uptrace/bun"
)

// lastUsedDebounce is how often the last use of a token is written at most, so
// a busy token does not turn every request into a write.
const lastUsedDebounce = time.Minute

// AccessTokens provides all database operations related to access tokens.
type AccessTokens struct {
	client *Store
}

// CreateParams describes a token to create.
type CreateParams struct {
	Name      string
	Scope     string
	ExpiresAt time.Time

	// MaxLifetime is the longest lifetime of a token, a token without a date
	// ends this long from now. Zero means no limit.
	MaxLifetime time.Duration
}

// List implements the listing of the tokens of a user that are not revoked,
// the newest first. Secrets are not part of it, nobody can read them again.
func (s *AccessTokens) List(ctx context.Context, userID string) ([]*model.AccessToken, error) {
	records := make([]*model.AccessToken, 0)

	if err := s.client.handle.NewSelect().
		Model(&records).
		Where("user_id = ?", userID).
		Where("revoked_at IS NULL").
		Order("created_at DESC").
		Scan(ctx); err != nil {
		return nil, err
	}

	return records, nil
}

// Create generates a token for the user and returns the record and the secret.
// The secret exists only in this result: the database holds its hash.
func (s *AccessTokens) Create(ctx context.Context, owner *model.User, params CreateParams) (*model.AccessToken, string, error) {
	kind := token.AccessKindUser

	if owner.Kind == model.UserKindService {
		kind = token.AccessKindService
	}

	if params.Scope == "" {
		params.Scope = model.AccessScopeWrite
	}

	if err := s.validate(params); err != nil {
		return nil, "", err
	}

	secret, err := token.NewAccess(kind)

	if err != nil {
		return nil, "", err
	}

	if params.ExpiresAt.IsZero() && params.MaxLifetime > 0 {
		params.ExpiresAt = time.Now().Add(params.MaxLifetime)
	}

	record := &model.AccessToken{
		UserID:    owner.ID,
		Kind:      kind,
		Name:      params.Name,
		Hint:      token.AccessHint(secret),
		Hash:      token.HashAccess(secret),
		Scope:     params.Scope,
		ExpiresAt: params.ExpiresAt,
	}

	if _, err := s.client.handle.NewInsert().
		Model(record).
		Exec(ctx); err != nil {
		return nil, "", err
	}

	return record, secret, nil
}

// Revoke revokes a token of the user, a token of somebody else is not found.
func (s *AccessTokens) Revoke(ctx context.Context, userID, id string) error {
	res, err := s.client.handle.NewUpdate().
		Model((*model.AccessToken)(nil)).
		Set("revoked_at = ?", time.Now().UTC()).
		Set("updated_at = ?", time.Now().UTC()).
		Where("id = ?", id).
		Where("user_id = ?", userID).
		Where("revoked_at IS NULL").
		Exec(ctx)

	if err != nil {
		return err
	}

	if count, err := res.RowsAffected(); err == nil && count == 0 {
		return ErrTokenNotFound
	}

	return nil
}

// RevokeAll revokes every token of the user.
func (s *AccessTokens) RevokeAll(ctx context.Context, userID string) error {
	return s.revokeAllIn(ctx, s.client.handle, userID)
}

// revokeAllIn revokes every token of the user inside the given transaction or
// database handle.
func (s *AccessTokens) revokeAllIn(ctx context.Context, db bun.IDB, userID string) error {
	_, err := db.NewUpdate().
		Model((*model.AccessToken)(nil)).
		Set("revoked_at = ?", time.Now().UTC()).
		Set("updated_at = ?", time.Now().UTC()).
		Where("user_id = ?", userID).
		Where("revoked_at IS NULL").
		Exec(ctx)

	return err
}

// Authenticate resolves the secret of a token to the token and its owner. It
// refuses unknown, expired and revoked tokens and tokens of an owner that is
// inactive, the owner is read live so a deactivation takes effect at once.
// Whatever is wrong, the answer is the same ErrTokenInvalid.
func (s *AccessTokens) Authenticate(ctx context.Context, secret string) (*model.AccessToken, *model.User, error) {
	kind, err := token.ParseAccess(secret)

	if err != nil {
		return nil, nil, ErrTokenInvalid
	}

	hash := token.HashAccess(secret)
	record := &model.AccessToken{}

	if err := s.client.handle.NewSelect().
		Model(record).
		Where("hash = ?", hash).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrTokenInvalid
		}

		return nil, nil, err
	}

	if subtle.ConstantTimeCompare([]byte(record.Hash), []byte(hash)) != 1 {
		return nil, nil, ErrTokenInvalid
	}

	now := time.Now()

	if record.Kind != kind || record.Revoked() || record.Expired(now) {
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

	if (kind == token.AccessKindService) != (owner.Kind == model.UserKindService) {
		return nil, nil, ErrTokenInvalid
	}

	s.touch(ctx, record, now)

	return record, owner, nil
}

// touch writes the last use of a token, at most once per debounce window.
func (s *AccessTokens) touch(ctx context.Context, record *model.AccessToken, now time.Time) {
	if !record.LastUsedAt.IsZero() && now.Sub(record.LastUsedAt) < lastUsedDebounce {
		return
	}

	if _, err := s.client.handle.NewUpdate().
		Model((*model.AccessToken)(nil)).
		Set("last_used_at = ?", now.UTC()).
		Where("id = ?", record.ID).
		Where("(last_used_at IS NULL OR last_used_at < ?)", now.Add(-lastUsedDebounce).UTC()).
		Exec(ctx); err != nil {
		// The use of a token is bookkeeping, it never fails a request.
		slog.Error(
			"Failed to write the last use of an access token",
			slog.Any("error", err),
			slog.String("token", record.ID),
		)

		return
	}

	record.LastUsedAt = now
}

func (s *AccessTokens) validate(params CreateParams) error {
	errs := validate.Errors{}

	if err := validation.Validate(
		params.Name,
		validation.Required,
		validation.Length(1, 255),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "name", Error: err})
	}

	if err := validation.Validate(
		params.Scope,
		validation.In(model.AccessScopeRead, model.AccessScopeWrite),
	); err != nil {
		errs.Errors = append(errs.Errors, validate.Error{Field: "scope", Error: err})
	}

	if !params.ExpiresAt.IsZero() {
		now := time.Now()

		if !params.ExpiresAt.After(now) {
			errs.Errors = append(errs.Errors, validate.Error{
				Field: "expires_at",
				Error: errors.New("must be in the future"),
			})
		} else if params.MaxLifetime > 0 && params.ExpiresAt.After(now.Add(params.MaxLifetime)) {
			errs.Errors = append(errs.Errors, validate.Error{
				Field: "expires_at",
				Error: fmt.Errorf("must not be later than %s from now", params.MaxLifetime),
			})
		}
	}

	if len(errs.Errors) > 0 {
		return errs
	}

	return nil
}

// Cleanup removes the tokens that expired or were revoked more than a week
// ago, it is the periodic cleanup job.
func (s *AccessTokens) Cleanup(ctx context.Context) error {
	limit := time.Now().UTC().Add(-7 * 24 * time.Hour)

	if _, err := s.client.handle.NewDelete().
		Model((*model.AccessToken)(nil)).
		Where("(revoked_at IS NOT NULL AND revoked_at < ?) OR (expires_at IS NOT NULL AND expires_at < ?)", limit, limit).
		Exec(ctx); err != nil {
		return fmt.Errorf("failed to clean up access tokens: %w", err)
	}

	return nil
}
