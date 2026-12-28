package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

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

func TestListDeadLettersByTimeReadsOnlyThePage(t *testing.T) {
	fixture := newAuthzFixture(t, "/")
	handler := adminHandler(t, fixture, &model.User{ID: "u1", Admin: true})

	fixture.broker.EXPECT().CountDead(gomock.Any()).Return(uint64(7), nil)
	fixture.broker.EXPECT().
		DeadLetters(gomock.Any(), queue.DeadQuery{Limit: 2, Skip: 1, NewestFirst: true}).
		Return([]queue.DeadLetter{
			{Sequence: 6, Queue: "b", Attempts: 5, Size: 3, Error: "boom"},
			{Sequence: 5, Queue: "a", Attempts: 1, TraceID: "abc"},
		}, uint64(5), nil)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/dead-letters?sort=failed_at&order=desc&limit=2&offset=1", nil))

	require.Equal(t, http.StatusOK, rec.Code)

	body := map[string]any{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.EqualValues(t, 7, body["total"])
	require.EqualValues(t, 2, body["limit"])
	require.EqualValues(t, 1, body["offset"])

	items := body["dead_letters"].([]any)
	require.Len(t, items, 2)
	require.EqualValues(t, 6, items[0].(map[string]any)["sequence"])
	require.NotContains(t, items[0], "payload")
	require.NotContains(t, items[0], "data")
}

func TestListDeadLettersOldestFirstByDefault(t *testing.T) {
	fixture := newAuthzFixture(t, "/")
	handler := adminHandler(t, fixture, &model.User{ID: "u1", Admin: true})

	fixture.broker.EXPECT().CountDead(gomock.Any()).Return(uint64(0), nil)
	fixture.broker.EXPECT().
		DeadLetters(gomock.Any(), queue.DeadQuery{Limit: 100}).
		Return([]queue.DeadLetter{}, uint64(0), nil)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/dead-letters", nil))

	require.Equal(t, http.StatusOK, rec.Code)
}

func TestListDeadLettersSortedInMemoryIsCapped(t *testing.T) {
	fixture := newAuthzFixture(t, "/")
	handler := adminHandler(t, fixture, &model.User{ID: "u1", Admin: true})

	page := func(from, count int) []queue.DeadLetter {
		letters := make([]queue.DeadLetter, 0, count)

		for i := 0; i < count; i++ {
			letters = append(letters, queue.DeadLetter{Sequence: uint64(from - i), Queue: string(rune('a' + (from-i)%26))})
		}

		return letters
	}

	fixture.broker.EXPECT().CountDead(gomock.Any()).Return(uint64(9000), nil)

	// The newest letters are read in pages of MaxDeadPage until 5000 are in.
	calls := 0
	cursor := uint64(0)

	fixture.broker.EXPECT().
		DeadLetters(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, query queue.DeadQuery) ([]queue.DeadLetter, uint64, error) {
			require.True(t, query.NewestFirst)
			require.Equal(t, cursor, query.Cursor)

			calls++
			letters := page(9000-(calls-1)*queue.MaxDeadPage, query.Limit)
			cursor = letters[len(letters)-1].Sequence

			return letters, cursor, nil
		}).
		Times(10)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/dead-letters?sort=queue&order=asc&limit=3&offset=0", nil))

	require.Equal(t, http.StatusOK, rec.Code)

	body := map[string]any{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.EqualValues(t, 9000, body["total"])
	require.Len(t, body["dead_letters"], 3)
	require.Equal(t, 10, calls, "5000 letters in pages of 500")
}

func TestListDeadLettersSortedInMemory(t *testing.T) {
	fixture := newAuthzFixture(t, "/")
	handler := adminHandler(t, fixture, &model.User{ID: "u1", Admin: true})

	fixture.broker.EXPECT().CountDead(gomock.Any()).Return(uint64(3), nil)
	fixture.broker.EXPECT().
		DeadLetters(gomock.Any(), queue.DeadQuery{Limit: queue.MaxDeadPage, NewestFirst: true}).
		Return([]queue.DeadLetter{
			{Sequence: 3, Queue: "c", Attempts: 3},
			{Sequence: 2, Queue: "a", Attempts: 1},
			{Sequence: 1, Queue: "b", Attempts: 5},
		}, uint64(0), nil)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/dead-letters?sort=queue&order=desc&limit=2&offset=1", nil))

	require.Equal(t, http.StatusOK, rec.Code)

	body := map[string]any{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))

	items := body["dead_letters"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "b", items[0].(map[string]any)["queue"])
	require.Equal(t, "a", items[1].(map[string]any)["queue"])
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
