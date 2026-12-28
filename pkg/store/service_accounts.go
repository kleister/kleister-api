package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/kleister/kleister-api/pkg/model"
)

// ListServiceAccounts implements the listing of all service accounts.
func (s *Users) ListServiceAccounts(ctx context.Context, params model.ListParams) ([]*model.User, int64, error) {
	records := make([]*model.User, 0)

	q := s.client.handle.NewSelect().
		Model(&records).
		Where("kind = ?", model.UserKindService)

	if val, ok := s.ValidSort(params.Sort); ok {
		q = q.Order(strings.Join([]string{val, sortOrder(params.Order)}, " "))
	}

	if params.Search != "" {
		q = s.client.SearchQuery(q, params.Search)
	}

	counter, err := q.Count(ctx)

	if err != nil {
		return nil, 0, err
	}

	if params.Limit > 0 {
		q = q.Limit(params.Limit)
	}

	if params.Offset > 0 {
		q = q.Offset(params.Offset)
	}

	if err := q.Scan(ctx); err != nil {
		return nil, int64(counter), err
	}

	return records, int64(counter), nil
}

// ShowServiceAccount implements the details of a service account, a person
// is not found here.
func (s *Users) ShowServiceAccount(ctx context.Context, name string) (*model.User, error) {
	record := &model.User{}

	if err := s.client.handle.NewSelect().
		Model(record).
		Where("(id = ? OR username = ?) AND kind = ?", name, name, model.UserKindService).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return record, ErrServiceAccountNotFound
		}

		return record, err
	}

	return record, nil
}

// CreateServiceAccount creates a non-interactive user: active, without a
// password and without an identity at a provider, so there is no way to log
// in as it, only access tokens.
func (s *Users) CreateServiceAccount(ctx context.Context, username, fullname string) (*model.User, error) {
	record := &model.User{
		Username: username,
		Fullname: fullname,
		Kind:     model.UserKindService,
		Active:   true,
	}

	if err := s.validate(ctx, record, false); err != nil {
		return nil, err
	}

	if _, err := s.client.handle.NewInsert().
		Model(record).
		Exec(ctx); err != nil {
		return nil, err
	}


	return s.ShowServiceAccount(ctx, record.ID)
}

// UpdateServiceAccount changes the name and the state of a service account,
// deactivating it ends the use of all its tokens at once.
func (s *Users) UpdateServiceAccount(ctx context.Context, record *model.User) (*model.User, error) {
	if record.Kind != model.UserKindService {
		return nil, ErrServiceAccountNotFound
	}

	if err := s.validate(ctx, record, true); err != nil {
		return nil, err
	}

	if _, err := s.client.handle.NewUpdate().
		Model(record).
		Where("id = ? AND kind = ?", record.ID, model.UserKindService).
		Exec(ctx); err != nil {
		return nil, err
	}


	return s.ShowServiceAccount(ctx, record.ID)
}

// DeleteServiceAccount removes a service account and with it its tokens.
func (s *Users) DeleteServiceAccount(ctx context.Context, name string) error {
	record, err := s.ShowServiceAccount(ctx, name)

	if err != nil {
		return err
	}

	if _, err := s.client.handle.NewDelete().
		Model((*model.User)(nil)).
		Where("id = ? AND kind = ?", record.ID, model.UserKindService).
		Exec(ctx); err != nil {
		return err
	}

	// The tokens go with the row by foreign key on databases that enforce it,
	// the explicit delete makes it hold everywhere.
	if _, err := s.client.handle.NewDelete().
		Model((*model.UserToken)(nil)).
		Where("user_id = ?", record.ID).
		Exec(ctx); err != nil {
		return err
	}

	return nil
}
