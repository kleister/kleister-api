package v1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/stretchr/testify/require"
)

type fakeDead struct {
	letters []queue.DeadLetter
	err     error
	retried []uint64
	dropped []uint64
	queries []queue.DeadLetterQuery
}

func (f *fakeDead) DeadLetters(_ context.Context, query queue.DeadLetterQuery) ([]queue.DeadLetter, uint64, error) {
	f.queries = append(f.queries, query)

	if f.err != nil {
		return nil, 0, f.err
	}

	ordered := slices.Clone(f.letters)

	if query.Descending {
		slices.Reverse(ordered)
	}

	result := []queue.DeadLetter{}
	skip := query.Skip

	for _, letter := range ordered {
		if query.Cursor > 0 && ((!query.Descending && letter.Sequence <= query.Cursor) || (query.Descending && letter.Sequence >= query.Cursor)) {
			continue
		}

		if skip > 0 {
			skip--

			continue
		}

		if len(result) == query.Limit {
			return result, result[len(result)-1].Sequence, nil
		}

		result = append(result, letter)
	}

	return result, 0, nil
}

func (f *fakeDead) CountDead(context.Context) (int64, error) {
	return int64(len(f.letters)), f.err
}

func (f *fakeDead) find(sequence uint64) error {
	for _, letter := range f.letters {
		if letter.Sequence == sequence {
			return f.err
		}
	}

	return queue.ErrDeadLetterNotFound
}

func (f *fakeDead) RetryDead(_ context.Context, sequence uint64) error {
	if err := f.find(sequence); err != nil {
		return err
	}

	f.retried = append(f.retried, sequence)

	return nil
}

func (f *fakeDead) DiscardDead(_ context.Context, sequence uint64) error {
	if err := f.find(sequence); err != nil {
		return err
	}

	f.dropped = append(f.dropped, sequence)

	return nil
}

func deadFixture() *fakeDead {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	return &fakeDead{letters: []queue.DeadLetter{
		{Sequence: 1, Queue: "cleanup", Error: "old", Attempts: 5, FailedAt: base, TraceID: "abc", Size: 3},
		{Sequence: 2, Queue: "watchdog", Error: "middle", Attempts: 1, FailedAt: base.Add(time.Hour), MessageID: "m"},
		{Sequence: 3, Queue: "cleanup", Error: "new", Attempts: 5, FailedAt: base.Add(2 * time.Hour)},
	}}
}

func TestListDeadLettersPagesByLimitAndOffset(t *testing.T) {
	fake := deadFixture()
	api := &API{jobs: fake}

	desc := ListDeadLettersParamsOrderDesc
	limit := PagingLimitParam(2)

	list := func(offset PagingOffsetParam) DeadLettersResponse {
		res := httptest.NewRecorder()
		api.ListDeadLetters(res, httptest.NewRequest(http.MethodGet, "/", nil), ListDeadLettersParams{Order: &desc, Limit: &limit, Offset: &offset})

		require.Equal(t, http.StatusOK, res.Code)
		require.NotContains(t, res.Body.String(), "payload")
		require.NotContains(t, res.Body.String(), "cursor")

		var body DeadLettersResponse
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))

		return body
	}

	first := list(0)
	require.EqualValues(t, 3, first.Total)
	require.Len(t, first.DeadLetters, 2)
	require.EqualValues(t, 3, first.DeadLetters[0].Sequence)
	require.EqualValues(t, 2, first.DeadLetters[1].Sequence)

	second := list(2)
	require.Len(t, second.DeadLetters, 1)
	require.EqualValues(t, 1, second.DeadLetters[0].Sequence)
	require.Equal(t, "abc", *second.DeadLetters[0].TraceID)

	// A page never reads more than it returns, nothing is loaded and sorted.
	for _, query := range fake.queries {
		require.LessOrEqual(t, query.Limit, 2)
	}
}

func TestListDeadLettersSortedInMemory(t *testing.T) {
	api := &API{jobs: deadFixture()}

	sortBy := SortColumnParam("queue")
	desc := ListDeadLettersParamsOrderDesc
	limit := PagingLimitParam(2)
	offset := PagingOffsetParam(1)

	res := httptest.NewRecorder()
	api.ListDeadLetters(res, httptest.NewRequest(http.MethodGet, "/", nil), ListDeadLettersParams{Sort: &sortBy, Order: &desc, Limit: &limit, Offset: &offset})

	require.Equal(t, http.StatusOK, res.Code)

	var body DeadLettersResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
	require.EqualValues(t, 3, body.Total)
	require.Len(t, body.DeadLetters, 2)
	// watchdog, cleanup 3, cleanup 1: the offset drops the first.
	require.EqualValues(t, 3, body.DeadLetters[0].Sequence)
	require.EqualValues(t, 1, body.DeadLetters[1].Sequence)

	sortBy = "attempts"
	res = httptest.NewRecorder()
	api.ListDeadLetters(res, httptest.NewRequest(http.MethodGet, "/", nil), ListDeadLettersParams{Sort: &sortBy})

	body = DeadLettersResponse{}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
	require.EqualValues(t, 2, body.DeadLetters[0].Sequence)

	sortBy = "colour"
	res = httptest.NewRecorder()
	api.ListDeadLetters(res, httptest.NewRequest(http.MethodGet, "/", nil), ListDeadLettersParams{Sort: &sortBy})
	require.Equal(t, http.StatusBadRequest, res.Code)
}

func TestListDeadLettersSortedLoadsAtMostFiveThousand(t *testing.T) {
	fake := &fakeDead{}

	for i := 1; i <= 5600; i++ {
		fake.letters = append(fake.letters, queue.DeadLetter{Sequence: uint64(i), Queue: "q", Attempts: i % 7})
	}

	api := &API{jobs: fake}
	sortBy := SortColumnParam("attempts")
	limit := PagingLimitParam(10)

	res := httptest.NewRecorder()
	api.ListDeadLetters(res, httptest.NewRequest(http.MethodGet, "/", nil), ListDeadLettersParams{Sort: &sortBy, Limit: &limit})

	var body DeadLettersResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
	require.EqualValues(t, 5000, body.Total)

	loaded := 0

	for _, query := range fake.queries {
		loaded += query.Limit
	}

	require.Equal(t, 5000, loaded)
}

func TestListDeadLettersAscendingByDefault(t *testing.T) {
	api := &API{jobs: deadFixture()}

	res := httptest.NewRecorder()
	api.ListDeadLetters(res, httptest.NewRequest(http.MethodGet, "/", nil), ListDeadLettersParams{})

	var body DeadLettersResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
	require.Len(t, body.DeadLetters, 3)
	require.EqualValues(t, 1, body.DeadLetters[0].Sequence)
}

func TestListDeadLettersFailure(t *testing.T) {
	api := &API{jobs: &fakeDead{err: errors.New("down")}}

	res := httptest.NewRecorder()
	api.ListDeadLetters(res, httptest.NewRequest(http.MethodGet, "/", nil), ListDeadLettersParams{})

	require.Equal(t, http.StatusInternalServerError, res.Code)
}

func TestRetryAndDiscardDeadLetter(t *testing.T) {
	fake := deadFixture()
	api := &API{jobs: fake}

	tests := []struct {
		name   string
		call   func(http.ResponseWriter, *http.Request)
		status int
	}{
		{"retry", func(w http.ResponseWriter, r *http.Request) { api.RetryDeadLetter(w, r, 2) }, http.StatusOK},
		{"retry missing", func(w http.ResponseWriter, r *http.Request) { api.RetryDeadLetter(w, r, 9) }, http.StatusNotFound},
		{"discard", func(w http.ResponseWriter, r *http.Request) { api.DiscardDeadLetter(w, r, 3) }, http.StatusOK},
		{"discard missing", func(w http.ResponseWriter, r *http.Request) { api.DiscardDeadLetter(w, r, 9) }, http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := httptest.NewRecorder()
			tt.call(res, httptest.NewRequest(http.MethodPost, "/", nil))

			require.Equal(t, tt.status, res.Code)
		})
	}

	require.Equal(t, []uint64{2}, fake.retried)
	require.Equal(t, []uint64{3}, fake.dropped)

	fake.err = errors.New("down")

	res := httptest.NewRecorder()
	api.RetryDeadLetter(res, httptest.NewRequest(http.MethodPost, "/", nil), 1)
	require.Equal(t, http.StatusInternalServerError, res.Code)
}

func TestDeadLetterEndpointsAreForPlatformAdminsOnly(t *testing.T) {
	spec, err := GetSpec()
	require.NoError(t, err)

	operations, err := LoadOperations(spec)
	require.NoError(t, err)

	for _, id := range []string{"ListDeadLetters", "RetryDeadLetter", "DiscardDeadLetter"} {
		found := false

		for _, op := range operations {
			if op.ID == id {
				found = true

				require.Equal(t, "admin", op.Rule.Relation)
				require.Equal(t, PlatformObject, op.Rule.Object)
			}
		}

		require.True(t, found, id)
	}
}
