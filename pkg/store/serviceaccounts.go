package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/kleister/kleister-api/pkg/model"
	"github.com/uptrace/bun"
)

// ServiceAccounts provides the database operations of service accounts: users
// of the kind service that have no password and no way to sign in, they act
// through their access tokens. Authorization treats them like any user.
type ServiceAccounts struct {
	client *Store
}

// List implements the listing of all service accounts.
func (s *ServiceAccounts) List(ctx context.Context, params model.ListParams) ([]*model.User, int64, error) {
	records := make([]*model.User, 0)

	q := s.client.handle.NewSelect().
		Model(&records).
		Where("user.kind = ?", model.UserKindService)

	if val, ok := s.client.Users.ValidSort(params.Sort); ok {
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

// Show implements the details for a specific service account, a human user is
// not found here.
func (s *ServiceAccounts) Show(ctx context.Context, name string) (*model.User, error) {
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

// Create implements the create of a new service account, active and without a
// password.
func (s *ServiceAccounts) Create(ctx context.Context, record *model.User) error {
	record.Kind = model.UserKindService
	record.Active = true
	record.Admin = false
	record.Password = ""
	record.Hashword = ""

	return s.client.Users.Create(ctx, record)
}

// Update implements the update of a service account. Deactivating one revokes
// its tokens at once, they would be refused anyway while it is inactive, and
// stay revoked when it is activated again.
func (s *ServiceAccounts) Update(ctx context.Context, record *model.User) error {
	record.Kind = model.UserKindService
	record.Password = ""
	record.Hashword = ""

	return s.client.handle.RunInTx(ctx, &sql.TxOptions{}, func(ctx context.Context, tx bun.Tx) error {
		if err := s.client.Users.validate(ctx, record, true); err != nil {
			return err
		}

		if _, err := tx.NewUpdate().
			Model(record).
			Column("username", "fullname", "email", "active", "updated_at").
			Where("id = ?", record.ID).
			Exec(ctx); err != nil {
			return err
		}

		if !record.Active {
			return s.client.Tokens.revokeAllIn(ctx, tx, record.ID)
		}

		return nil
	})
}

// Delete implements the deletion of a service account with its tokens and
// permissions.
func (s *ServiceAccounts) Delete(ctx context.Context, name string) error {
	record, err := s.Show(ctx, name)

	if err != nil {
		return err
	}

	return s.client.Users.Delete(ctx, record.ID)
}
