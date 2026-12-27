package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kleister/kleister-api/pkg/model"
)

const (
	// DemoPassword is the password assigned to every demo user.
	DemoPassword = "p455w0rd"
)

var (
	// ErrDemoExists is returned if the demo data has already been bootstrapped.
	ErrDemoExists = errors.New("demo data already exists")
)

type demoUser struct {
	username string
	fullname string
	email    string
	admin    bool
	active   bool
}

type demoGroup struct {
	name  string
	users map[string]string
}

type demoMod struct {
	name        string
	side        string
	description string
	author      string
}

type demoPack struct {
	name    string
	website string
}

var (
	demoUsers = []demoUser{
		{"alice", "Alice Anderson", "alice@example.com", true, true},
		{"bob", "Bob Brown", "bob@example.com", false, true},
		{"carol", "Carol Clark", "carol@example.com", false, true},
		{"dave", "Dave Davis", "dave@example.com", false, false},
	}

	demoGroups = []demoGroup{
		{"Operators", map[string]string{"alice": "admin", "bob": "user"}},
		{"Developers", map[string]string{"bob": "admin", "carol": "user"}},
		{"Auditors", map[string]string{"dave": "user"}},
	}

	demoMods = []demoMod{
		{"Demo Mod", "both", "A mod that exists to have something in the list", "alice"},
		{"Client Helper", "client", "A client side only helper", "bob"},
	}

	demoPacks = []demoPack{
		{"Demo Pack", "https://example.com/demo-pack"},
		{"Sandbox Pack", "https://example.com/sandbox-pack"},
	}
)

// Demo bootstraps the database with demo data covering all entities: users, groups, mods and packs.
// Everything is created through the regular store methods on behalf of the
// given admin, so authorization tuples are written as well. It is a no-op
// returning ErrDemoExists if the demo groups are already present.
func (s *Store) Demo(ctx context.Context, admin *model.User) error {
	previous := s.principal
	s.principal = admin

	defer func() { s.principal = previous }()

	if _, err := s.Groups.Show(ctx, strings.ToLower(demoGroups[0].name)); err == nil {
		return ErrDemoExists
	} else if !errors.Is(err, ErrGroupNotFound) {
		return err
	}

	users, err := s.demoUsers(ctx)

	if err != nil {
		return fmt.Errorf("failed to create demo users: %w", err)
	}

	if err := s.demoGroups(ctx, users); err != nil {
		return fmt.Errorf("failed to create demo groups: %w", err)
	}

	if err := s.demoContent(ctx); err != nil {
		return fmt.Errorf("failed to create demo content: %w", err)
	}

	return nil
}

func (s *Store) demoUsers(ctx context.Context) (map[string]*model.User, error) {
	result := make(map[string]*model.User, len(demoUsers))

	for _, row := range demoUsers {
		record, err := s.Users.Show(ctx, row.username)

		if err == nil {
			result[row.username] = record

			continue
		}

		if !errors.Is(err, ErrUserNotFound) {
			return nil, err
		}

		record = &model.User{
			Username: row.username,
			Password: DemoPassword,
			Email:    row.email,
			Fullname: row.fullname,
			Admin:    row.admin,
			Active:   row.active,
		}

		if err := s.Users.Create(ctx, record); err != nil {
			return nil, err
		}

		result[row.username] = record
	}

	return result, nil
}

func (s *Store) demoGroups(ctx context.Context, users map[string]*model.User) error {
	for _, row := range demoGroups {
		record, err := s.Groups.Show(ctx, strings.ToLower(row.name))

		if errors.Is(err, ErrGroupNotFound) {
			record = &model.Group{Name: row.name}
			err = s.Groups.Create(ctx, record)
		}

		if err != nil {
			return err
		}

		for username, perm := range row.users {
			if err := s.Groups.AttachUser(ctx, model.UserGroupParams{
				UserID:  users[username].ID,
				GroupID: record.ID,
				Perm:    perm,
			}); err != nil && !errors.Is(err, ErrAlreadyAssigned) {
				return err
			}
		}
	}

	return nil
}

// demoContent creates the mods and packs of the demo.
func (s *Store) demoContent(ctx context.Context) error {
	for _, row := range demoMods {
		record := &model.Mod{
			Name:        row.name,
			Side:        row.side,
			Description: row.description,
			Author:      row.author,
			Public:      true,
		}

		if err := s.Mods.Create(ctx, record); err != nil {
			return fmt.Errorf("failed to create demo mod %s: %w", row.name, err)
		}
	}

	for _, row := range demoPacks {
		record := &model.Pack{
			Name:    row.name,
			Website: row.website,
			Public:  true,
		}

		if err := s.Packs.Create(ctx, record); err != nil {
			return fmt.Errorf("failed to create demo pack %s: %w", row.name, err)
		}
	}

	return nil
}
