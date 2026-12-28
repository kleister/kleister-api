package v1

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/render"
	"github.com/kleister/kleister-api/pkg/queue"
)

// maxDeadSortLoad is how many dead letters a sort by something other than
// time loads into memory, the newest ones.
const maxDeadSortLoad = 5000

// ListDeadLetters implements the v1.ServerInterface. A list in the order of
// time (sort sequence or failed_at, the default) walks the stream and reads
// the page only. Any other sort needs them all, and loads the newest
// maxDeadSortLoad of them.
func (a *API) ListDeadLetters(w http.ResponseWriter, r *http.Request, params ListDeadLettersParams) {
	ctx := r.Context()

	limit := int64(100)
	offset := int64(0)

	if params.Limit != nil && *params.Limit > 0 {
		limit = min(int64(*params.Limit), queue.MaxDeadPage)
	}

	if params.Offset != nil && *params.Offset > 0 {
		offset = int64(*params.Offset)
	}

	column := strings.ToLower(FromPtr(params.Sort))
	desc := params.Order != nil && *params.Order == "desc"

	total, err := a.broker.CountDead(ctx)

	var letters []queue.DeadLetter

	if err == nil {
		switch column {
		case "", "sequence", "failed_at":
			letters, _, err = a.broker.DeadLetters(ctx, queue.DeadQuery{
				Limit:       int(limit),
				Skip:        int(min(offset, int64(math.MaxInt32))),
				NewestFirst: desc,
			})
		default:
			letters, err = a.loadDeadLetters(ctx)

			if err == nil {
				sortDeadLetters(letters, column, desc)

				start := min(offset, int64(len(letters)))
				letters = letters[start:min(start+limit, int64(len(letters)))]
			}
		}
	}

	if err != nil {
		slog.Error(
			"Failed to load dead letters",
			slog.Any("error", err),
			slog.String("action", "ListDeadLetters"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to load dead letters"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	payload := make([]DeadLetter, 0, len(letters))

	for _, letter := range letters {
		payload = append(payload, a.convertDeadLetter(letter))
	}

	render.JSON(w, r, DeadLettersResponse{
		Total:       int64(total),
		Limit:       limit,
		Offset:      offset,
		DeadLetters: payload,
	})
}

// loadDeadLetters reads the newest dead letters, at most maxDeadSortLoad.
func (a *API) loadDeadLetters(ctx context.Context) ([]queue.DeadLetter, error) {
	letters := []queue.DeadLetter{}
	cursor := uint64(0)

	for len(letters) < maxDeadSortLoad {
		page, next, err := a.broker.DeadLetters(ctx, queue.DeadQuery{
			Limit:       min(queue.MaxDeadPage, maxDeadSortLoad-len(letters)),
			Cursor:      cursor,
			NewestFirst: true,
		})

		if err != nil {
			return nil, err
		}

		letters = append(letters, page...)

		if next == 0 {
			break
		}

		cursor = next
	}

	return letters, nil
}

// RetryDeadLetter implements the v1.ServerInterface.
func (a *API) RetryDeadLetter(w http.ResponseWriter, r *http.Request, sequence DeadLetterSequence) {
	a.settleDeadLetter(w, r, sequence, a.broker.RetryDead, "RetryDeadLetter", "Successfully enqueued the job again")
}

// DiscardDeadLetter implements the v1.ServerInterface.
func (a *API) DiscardDeadLetter(w http.ResponseWriter, r *http.Request, sequence DeadLetterSequence) {
	a.settleDeadLetter(w, r, sequence, a.broker.DiscardDead, "DiscardDeadLetter", "Successfully discarded the job")
}

func (a *API) settleDeadLetter(w http.ResponseWriter, r *http.Request, sequence DeadLetterSequence, settle func(ctx context.Context, seq uint64) error, action, message string) {
	if sequence <= 0 {
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to find dead letter"),
			Status:  ToPtr(http.StatusNotFound),
		})

		return
	}

	if err := settle(r.Context(), uint64(sequence)); err != nil {
		if errors.Is(err, queue.ErrDeadNotFound) {
			a.RenderNotify(w, r, Notification{
				Message: ToPtr("Failed to find dead letter"),
				Status:  ToPtr(http.StatusNotFound),
			})

			return
		}

		slog.Error(
			"Failed to settle dead letter",
			slog.Any("error", err),
			slog.String("action", action),
			slog.Int64("sequence", sequence),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to settle dead letter"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr(message),
		Status:  ToPtr(http.StatusOK),
	})
}

func sortDeadLetters(letters []queue.DeadLetter, column string, desc bool) {
	slices.SortStableFunc(letters, func(a, b queue.DeadLetter) int {
		var result int

		switch strings.ToLower(column) {
		case "queue":
			result = cmp.Compare(a.Queue, b.Queue)
		case "attempts":
			result = cmp.Compare(a.Attempts, b.Attempts)
		case "failed_at":
			result = a.FailedAt.Compare(b.FailedAt)
		default:
			result = cmp.Compare(a.Sequence, b.Sequence)
		}

		if desc {
			return -result
		}

		return result
	})
}

func (a *API) convertDeadLetter(record queue.DeadLetter) DeadLetter {
	return DeadLetter{
		Sequence: ToPtr(int64(record.Sequence)),
		Queue:    ToPtr(record.Queue),
		Error:    ToPtr(record.Error),
		Reason:   ToPtr(record.Reason),
		Attempts: ToPtr(record.Attempts),
		FailedAt: ToPtr(record.FailedAt),
		TraceID:  ToPtr(record.TraceID),
		Size:     ToPtr(record.Size),
	}
}
