package v1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/authn"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// newcomer creates a local user at the issuer that the server does not know
// yet and returns its token.
func (s *tokenStack) newcomer(t *testing.T, username, email string) string {
	t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), 10)
	require.NoError(t, err)
	require.NoError(t, s.issuer.SetPassword(context.Background(), "", username, email, string(hash), false))

	return s.signIn(t, email)
}

func (s *tokenStack) get(t *testing.T, bearer, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/v1"+target, nil)

	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}

	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)

	return rec
}

func TestFirstLoginProvisionsTheUser(t *testing.T) {
	s := newTokenStack(t)
	bearer := s.newcomer(t, "grace", "grace@example.com")

	rec := s.get(t, bearer, "/profile/self")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "grace")

	user, err := s.api.storage.Users.Show(context.Background(), "grace")
	require.NoError(t, err)
	require.True(t, user.Active)
	require.False(t, user.Admin)
	require.Equal(t, "grace@example.com", user.Email)

	// The next token finds the same user.
	require.Equal(t, http.StatusOK, s.get(t, s.newcomer(t, "grace", "grace@example.com"), "/profile/self").Code)

	_, count, err := s.api.storage.Users.List(context.Background(), model.ListParams{})
	require.NoError(t, err)
	require.EqualValues(t, 3, count)
}

func TestPreprovisioningRefusesStrangers(t *testing.T) {
	s := newTokenStack(t)
	s.api.config.Auth.Provision = config.ProvisionRequirePreprovisioned

	require.Equal(t, http.StatusUnauthorized, s.get(t, s.newcomer(t, "grace", "grace@example.com"), "/profile/self").Code)

	// A user that exists is linked by its verified e-mail address.
	require.Equal(t, http.StatusOK, s.get(t, s.signIn(t, s.human.Email), "/profile/self").Code)
}

func TestInactiveUsersAreRefused(t *testing.T) {
	s := newTokenStack(t)
	bearer := s.signIn(t, s.human.Email)

	require.Equal(t, http.StatusOK, s.get(t, bearer, "/profile/self").Code)

	human := *s.human
	human.Active = false
	require.NoError(t, s.api.storage.Users.Update(context.Background(), &human))

	// The answer for a user is remembered for a few seconds.
	s.api.linked = authn.NewCache[*model.User](time.Second, time.Now)

	require.Equal(t, http.StatusUnauthorized, s.get(t, bearer, "/profile/self").Code)
}

func TestClaimsPromoteAdmins(t *testing.T) {
	s := newTokenStack(t)
	s.api.admins = authn.AdminsFrom(&config.Config{Admin: config.Admin{Emails: []string{"*@ops.example.com"}}})

	s.newcomer(t, "sre", "sre@ops.example.com")
	require.Equal(t, http.StatusOK, s.get(t, s.signIn(t, "sre@ops.example.com"), "/users").Code)

	user, err := s.api.storage.Users.Show(context.Background(), "sre")
	require.NoError(t, err)
	require.True(t, user.Admin)

	dev := s.newcomer(t, "dev", "dev@example.com")
	require.Equal(t, http.StatusOK, s.get(t, dev, "/profile/self").Code)

	user, err = s.api.storage.Users.Show(context.Background(), "dev")
	require.NoError(t, err)
	require.False(t, user.Admin)
}

func TestInvalidIssuerTokensAreRefused(t *testing.T) {
	s := newTokenStack(t)

	for _, bad := range []string{"", "not-a-token", "klt_pat_invalid"} {
		require.Equal(t, http.StatusUnauthorized, s.get(t, bad, "/profile/self").Code, bad)
	}
}
