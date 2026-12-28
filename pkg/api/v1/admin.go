package v1

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/render"
	"github.com/kleister/kleister-api/pkg/queue"
)

// ListDeadLetters implements the v1.ServerInterface. The dead letter queue is
// small by nature, it is read as a whole to sort it and cut the page.
func (a *API) ListDeadLetters(w http.ResponseWriter, r *http.Request, params ListDeadLettersParams) {
	ctx := r.Context()

	letters := []queue.DeadLetter{}
	cursor := uint64(0)

	for {
		page, next, err := a.broker.DeadLetters(ctx, queue.MaxDeadPage, cursor)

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

		letters = append(letters, page...)

		if next == 0 {
			break
		}

		cursor = next
	}

	sortDeadLetters(letters, FromPtr(params.Sort), params.Order != nil && *params.Order == "desc")

	limit := int64(100)
	offset := int64(0)

	if params.Limit != nil && *params.Limit > 0 {
		limit = int64(*params.Limit)
	}

	if params.Offset != nil && *params.Offset > 0 {
		offset = int64(*params.Offset)
	}

	total := int64(len(letters))
	start := min(offset, total)
	end := min(start+limit, total)

	payload := make([]DeadLetter, 0, end-start)

	for _, letter := range letters[start:end] {
		payload = append(payload, a.convertDeadLetter(letter))
	}

	render.JSON(w, r, DeadLettersResponse{
		Total:       total,
		Limit:       limit,
		Offset:      offset,
		DeadLetters: payload,
	})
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
