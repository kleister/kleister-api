package command

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/kleister/kleister-api/pkg/authn/dex"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/store"
	"golang.org/x/crypto/bcrypt"
)

// dexHandler is the handler of the embedded issuer, nil without one.
func dexHandler(embedded *dex.Embedded) http.Handler {
	if embedded == nil {
		return nil
	}

	return embedded.Handler()
}

// bootstrapAdmin makes sure the admin of admin.* exists as a user of the
// server and, with the embedded identity provider, as a local user of it.
// The password is hashed here and handed to the identity provider, the server
// never stores it. Without a password the admin has no local login, there is
// no default one.
func bootstrapAdmin(ctx context.Context, cfg *config.Config, storage *store.Store, embedded *dex.Embedded) error {
	username, err := config.Value(cfg.Admin.Username)

	if err != nil {
		return fmt.Errorf("failed to parse admin username secret: %w", err)
	}

	password, err := config.Value(cfg.Admin.Password)

	if err != nil {
		return fmt.Errorf("failed to parse admin password secret: %w", err)
	}

	email, err := config.Value(cfg.Admin.Email)

	if err != nil {
		return fmt.Errorf("failed to parse admin email secret: %w", err)
	}

	if err := storage.Admin(username, email); err != nil {
		return err
	}

	slog.Info(
		"Admin successfully stored",
		slog.String("username", username),
		slog.String("email", email),
	)

	if embedded == nil || !cfg.Auth.Dex.LocalUsers {
		return nil
	}

	if password == "" {
		slog.Warn(
			"No admin password configured, the admin has no local login",
			slog.String("username", username),
		)

		return nil
	}

	if email == "" {
		return errors.New("admin.email is required, the admin signs in with it")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)

	if err != nil {
		return fmt.Errorf("failed to hash the admin password: %w", err)
	}

	return embedded.SetPassword(
		ctx,
		"",
		username,
		email,
		string(hash),
		cfg.Admin.PasswordPolicy == config.PasswordPolicyEnforce,
	)
}
