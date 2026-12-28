package command

import (
	"context"
	"errors"
	"fmt"
	dexstorage "github.com/dexidp/dex/storage"
	"io"
	"log/slog"
	"net/http"

	"github.com/kleister/kleister-api/pkg/authn/dex"
	dexstore "github.com/kleister/kleister-api/pkg/authn/dex/store"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/secret"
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

// localPasswords is the storage of the local users of the embedded identity
// provider, which lives in the main database, nil without local users.
func localPasswords(cfg *config.Config, storage *store.Store) dexstorage.Storage {
	if cfg.Auth.Mode != config.AuthModeEmbedded || !cfg.Auth.Dex.LocalUsers {
		return nil
	}

	return dexstore.New(storage.Handle())
}

// adminPasswordLength is the length of a generated admin password.
const adminPasswordLength = 24

// generatePassword creates the password of an admin that has none configured,
// a variable so that a test can make the random source fail.
var generatePassword = func() string {
	return secret.Generate(adminPasswordLength)
}

// bootstrapAdmin makes sure the admin of admin.* exists as a user of the
// server and, with local users, in the storage of the identity provider.
// The password is hashed here, the server never stores it.
//
// A new local admin always gets a password: admin.password, or a generated one
// that is written once to notice (never to the log) when that is empty. An
// existing one keeps its password, only the policy enforce with a configured
// admin.password sets it again. passwords is nil without local users.
func bootstrapAdmin(ctx context.Context, cfg *config.Config, storage *store.Store, passwords dexstorage.Storage, notice io.Writer) error {
	username, email := cfg.Admin.Username, cfg.Admin.Email

	if err := storage.Admin(username, email); err != nil {
		return err
	}

	slog.Info(
		"Admin successfully stored",
		slog.String("username", username),
		slog.String("email", email),
	)

	if passwords == nil {
		return nil
	}

	if email == "" {
		return errors.New("admin.email is required, the admin signs in with it")
	}

	exists, err := dex.HasPassword(ctx, passwords, email)

	if err != nil {
		return fmt.Errorf("failed to look up the admin login: %w", err)
	}

	password, generated := cfg.Admin.Password, false

	switch {
	case !exists && password == "":
		if password, generated = generatePassword(), true; len(password) < adminPasswordLength {
			return errors.New("failed to generate a password for the admin")
		}
	case exists && (cfg.Admin.PasswordPolicy != config.PasswordPolicyEnforce || password == ""):
		return nil
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)

	if err != nil {
		return fmt.Errorf("failed to hash the admin password: %w", err)
	}

	if err := dex.SetPassword(ctx, passwords, "", username, email, string(hash), exists); err != nil {
		return err
	}

	if generated {
		// The one place a password is shown, once, and not through the logger.
		_, _ = fmt.Fprintf(
			notice,
			"\n==== Generated password for admin %q: %s ====\nIt is shown only once, change it after the first sign in.\n\n",
			username,
			password,
		)
	}

	return nil
}
