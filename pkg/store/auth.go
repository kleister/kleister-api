package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/Machiel/slugify"
	"github.com/dchest/uniuri"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/uptrace/bun"
)

// Auth provides all database operations related to auth.
type Auth struct {
	client *Store
}

// Identity is a login a token verified at an identity provider.
type Identity struct {
	// Issuer and Subject name the user at the provider.
	Issuer  string
	Subject string
	// Username, Email and Fullname as the provider reports them.
	Username string
	Email    string
	Fullname string
	// EmailVerified is true when the provider vouches for the e-mail address,
	// only then it links a login to an existing user.
	EmailVerified bool
	// Admin is true when the configuration promotes the identity to platform
	// admin. It grants, it never takes away what an admin granted by hand.
	Admin bool
}

const (
	// ProvisionAllow creates a user at the first login.
	ProvisionAllow = "allow"
	// ProvisionRequirePreprovisioned accepts only users that exist already.
	ProvisionRequirePreprovisioned = "require-preprovisioned"
)

// Link finds the user of a verified identity, or creates it. The user is the
// one that is linked to the (issuer, subject) pair already, or else the first
// user the ordered claims of linkBy find, or else a new one unless the
// provisioning requires pre-provisioned users. The identity is remembered, so
// the next login finds it by the subject.
func (s *Auth) Link(ctx context.Context, id Identity, linkBy []string, provision string) (*model.User, error) {
	if id.Issuer == "" || id.Subject == "" {
		return nil, ErrNotProvisioned
	}

	var (
		record *model.User
		err    error
	)

	// Two first requests of a new user race for the same rows, the second
	// one finds what the first one stored.
	for range 2 {
		if record, err = s.link(ctx, id, linkBy, provision); err == nil || errors.Is(err, ErrNotProvisioned) {
			break
		}
	}

	if err != nil {
		return nil, err
	}

	if err := s.populateAccess(ctx, record); err != nil {
		return nil, err
	}

	return record, nil
}

func (s *Auth) link(ctx context.Context, id Identity, linkBy []string, provision string) (*model.User, error) {
	record := &model.User{}

	err := s.client.handle.RunInTx(ctx, &sql.TxOptions{}, func(ctx context.Context, tx bun.Tx) error {
		auth := &model.UserAuth{}

		found := false

		if err := tx.NewSelect().
			Model(auth).
			Where("provider = ? AND ref = ?", id.Issuer, id.Subject).
			Scan(ctx); err == nil {
			if err := tx.NewSelect().
				Model(record).
				Relation("Auths").
				Where("user.id = ?", auth.UserID).
				Scan(ctx); err != nil {
				return err
			}

			found = true
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		for _, claim := range linkBy {
			if found {
				break
			}

			query := tx.NewSelect().
				Model(record).
				Relation("Auths").
				Where("user.kind = ?", model.UserKindHuman)

			switch claim {
			case "email":
				if id.Email == "" || !id.EmailVerified {
					continue
				}

				query = query.Where("LOWER(user.email) = ?", strings.ToLower(id.Email))
			case "username", "upn":
				if id.Username == "" {
					continue
				}

				query = query.Where("LOWER(user.username) = ?", strings.ToLower(id.Username))
			default:
				continue
			}

			if err := query.Scan(ctx); err == nil {
				found = true
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}

		if !found {
			if provision == ProvisionRequirePreprovisioned {
				return ErrNotProvisioned
			}

			name := id.Username

			if name == "" && id.Email != "" {
				name, _, _ = strings.Cut(id.Email, "@")
			}

			if name == "" {
				name = id.Subject
			}

			record = &model.User{
				Email:    id.Email,
				Fullname: id.Fullname,
				Admin:    id.Admin,
				Active:   true,
			}

			record.Username = s.slugify(ctx, tx, name, "")

			if _, err := tx.NewInsert().Model(record).Exec(ctx); err != nil {
				return err
			}
		} else if id.Admin && !record.Admin {
			record.Admin = true

			if _, err := tx.NewUpdate().
				Model(record).
				Column("admin", "updated_at").
				Where("id = ?", record.ID).
				Exec(ctx); err != nil {
				return err
			}
		}

		auth.UserID = record.ID
		auth.Provider = id.Issuer
		auth.Ref = id.Subject
		auth.Login = id.Username
		auth.Email = id.Email
		auth.Name = id.Fullname

		if auth.ID != "" {
			_, err := tx.NewUpdate().
				Model(auth).
				Where("id = ?", auth.ID).
				Exec(ctx)

			return err
		}

		_, err := tx.NewInsert().Model(auth).Exec(ctx)

		return err
	})

	return record, err
}

func (s *Auth) slugify(ctx context.Context, db bun.Tx, value, id string) string {
	var (
		slug string
	)

	for i := 0; true; i++ {
		if i == 0 {
			slug = slugify.Slugify(value)
		} else {
			slug = slugify.Slugify(
				fmt.Sprintf("%s-%s", value, uniuri.NewLen(6)),
			)
		}

		query := db.NewSelect().
			Model((*model.User)(nil)).
			Where("username = ?", slug)

		if id != "" {
			query = query.Where(
				"id != ?",
				id,
			)
		}

		if count, err := query.Count(
			ctx,
		); err == nil && count == 0 {
			break
		}
	}

	return slug
}

// ByID tries to authenticate a user based on identifier.
func (s *Auth) ByID(ctx context.Context, userID string) (*model.User, error) {
	record := &model.User{}

	if err := s.client.handle.NewSelect().
		Model(record).
		Relation("Auths").
		Where("id = ?", userID).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return record, ErrUserNotFound
		}

		return record, err
	}

	if err := s.populateAccess(ctx, record); err != nil {
		return record, err
	}

	return record, nil
}

// populateAccess fills in the effective groups/mods/packs a user has direct
// access to, replacing the former bun eager-loaded relations now that those
// assignments live as OpenFGA tuples rather than database rows.
func (s *Auth) populateAccess(ctx context.Context, record *model.User) error {
	groups, err := authzUserAssignments(ctx, s.client.authz, "group", record.ID)

	if err != nil {
		return err
	}

	for groupID, a := range groups {
		group, err := s.client.Groups.Show(ctx, groupID)

		if err != nil {
			if errors.Is(err, ErrGroupNotFound) {
				continue
			}

			return err
		}

		record.Groups = append(record.Groups, &model.UserGroup{
			UserID:    record.ID,
			GroupID:   group.ID,
			Group:     group,
			Perm:      a.Perm,
			CreatedAt: a.CreatedAt,
			UpdatedAt: a.CreatedAt,
		})
	}

	mods, err := authzUserAssignments(ctx, s.client.authz, "mod", record.ID)

	if err != nil {
		return err
	}

	for modID, a := range mods {
		mod, err := s.client.Mods.Show(ctx, modID)

		if err != nil {
			if errors.Is(err, ErrModNotFound) {
				continue
			}

			return err
		}

		record.Mods = append(record.Mods, &model.UserMod{
			UserID:    record.ID,
			ModID:     mod.ID,
			Mod:       mod,
			Perm:      a.Perm,
			CreatedAt: a.CreatedAt,
			UpdatedAt: a.CreatedAt,
		})
	}

	packs, err := authzUserAssignments(ctx, s.client.authz, "pack", record.ID)

	if err != nil {
		return err
	}

	for packID, a := range packs {
		pack, err := s.client.Packs.Show(ctx, packID)

		if err != nil {
			if errors.Is(err, ErrPackNotFound) {
				continue
			}

			return err
		}

		record.Packs = append(record.Packs, &model.UserPack{
			UserID:    record.ID,
			PackID:    pack.ID,
			Pack:      pack,
			Perm:      a.Perm,
			CreatedAt: a.CreatedAt,
			UpdatedAt: a.CreatedAt,
		})
	}

	return nil
}
