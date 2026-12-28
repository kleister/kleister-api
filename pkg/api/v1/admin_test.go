package v1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// adminHandler serves the real handlers behind the authorization, as the
// router does, for the given user.
func adminHandler(t *testing.T, fixture *authzFixture, user *model.User) http.Handler {
	t.Helper()

	mux := chi.NewRouter()
	mux.Use(current.Middleware)
	mux.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			current.SetUser(r.Context(), user)
			next.ServeHTTP(w, r)
		})
	})

	HandlerWithOptions(fixture.api, ChiServerOptions{
		BaseRouter:  mux,
		BaseURL:     "/api/v1",
		Middlewares: []MiddlewareFunc{fixture.api.Authorize},
	})

	return mux
}

func TestListDeadLettersSortsPagesAndHidesPayloads(t *testing.T) {
	fixture := newAuthzFixture(t, "/")
	handler := adminHandler(t, fixture, &model.User{ID: "u1", Admin: true})

	now := time.Now()

	fixture.broker.EXPECT().
		DeadLetters(gomock.Any(), queue.MaxDeadPage, uint64(0)).
		Return([]queue.DeadLetter{
			{Sequence: 1, Queue: "b", Attempts: 5, FailedAt: now, Size: 3, Error: "boom"},
			{Sequence: 2, Queue: "a", Attempts: 1, FailedAt: now.Add(time.Minute), TraceID: "abc"},
			{Sequence: 3, Queue: "c", Attempts: 3, FailedAt: now.Add(2 * time.Minute)},
		}, uint64(0), nil)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/dead-letters?sort=queue&order=desc&limit=2&offset=1", nil))

	require.Equal(t, http.StatusOK, rec.Code)

	body := map[string]any{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.EqualValues(t, 3, body["total"])
	require.EqualValues(t, 2, body["limit"])
	require.EqualValues(t, 1, body["offset"])

	items := body["dead_letters"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "b", items[0].(map[string]any)["queue"])
	require.Equal(t, "a", items[1].(map[string]any)["queue"])
	require.NotContains(t, items[0], "payload")
	require.NotContains(t, items[0], "data")
}

func TestRetryAndDiscardDeadLetters(t *testing.T) {
	fixture := newAuthzFixture(t, "/")
	handler := adminHandler(t, fixture, &model.User{ID: "u1", Admin: true})

	fixture.broker.EXPECT().RetryDead(gomock.Any(), uint64(7)).Return(nil)
	fixture.broker.EXPECT().RetryDead(gomock.Any(), uint64(8)).Return(queue.ErrDeadNotFound)
	fixture.broker.EXPECT().DiscardDead(gomock.Any(), uint64(7)).Return(nil)
	fixture.broker.EXPECT().DiscardDead(gomock.Any(), uint64(9)).Return(queue.ErrDeadNotFound)

	cases := []struct {
		method, path string
		status       int
	}{
		{http.MethodPost, "/api/v1/admin/dead-letters/7/retry", http.StatusOK},
		{http.MethodPost, "/api/v1/admin/dead-letters/8/retry", http.StatusNotFound},
		{http.MethodDelete, "/api/v1/admin/dead-letters/7", http.StatusOK},
		{http.MethodDelete, "/api/v1/admin/dead-letters/9", http.StatusNotFound},
	}

	for _, tc := range cases {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))

		body := map[string]any{}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.EqualValues(t, tc.status, body["status"], tc.path)
	}
}

func TestDeadLettersAreForPlatformAdminsOnly(t *testing.T) {
	fixture := newAuthzFixture(t, "/")
	handler := adminHandler(t, fixture, &model.User{ID: "u2"})

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/admin/dead-letters"},
		{http.MethodPost, "/api/v1/admin/dead-letters/1/retry"},
		{http.MethodDelete, "/api/v1/admin/dead-letters/1"},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))

		require.Equal(t, http.StatusForbidden, rec.Code, tc.path)
	}
}
