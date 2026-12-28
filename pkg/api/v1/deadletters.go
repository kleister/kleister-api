package v1

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/go-chi/render"
	"github.com/kleister/kleister-api/pkg/queue"
)

// maxSortedDeadLetters bounds how many dead letters a listing loads into
// memory to sort them by something else than the time they arrived. The queue
// keeps the jobs of a few weeks at most and is meant to stay close to empty.
const maxSortedDeadLetters = 5000

// deadLetterPage is how many entries one read of the broker returns while the
// queue is loaded for sorting.
const deadLetterPage = 500

// DeadLetterQueue is the part of the broker the dead letter endpoints use.
type DeadLetterQueue interface {
	DeadLetters(ctx context.Context, query queue.DeadLetterQuery) ([]queue.DeadLetter, uint64, error)
	CountDead(ctx context.Context) (int64, error)
	RetryDead(ctx context.Context, sequence uint64) error
	DiscardDead(ctx context.Context, sequence uint64) error
}

// ListDeadLetters implements the v1.ServerInterface.
func (a *API) ListDeadLetters(w http.ResponseWriter, r *http.Request, params ListDeadLettersParams) {
	ctx := r.Context()

	column, limit, offset, _ := toPageParams(params.Sort, params.Limit, params.Offset, nil)
	descending := params.Order != nil && FromPtr(params.Order) == ListDeadLettersParamsOrderDesc

	var (
		records []queue.DeadLetter
		total   int64
		err     error
	)

	switch column {
	case "", "failed_at":
		records, total, err = a.pageDeadLetters(ctx, limit, offset, descending)
	case "queue", "attempts":
		records, total, err = a.sortDeadLetters(ctx, column, limit, offset, descending)
	default:
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Unknown sort column, use failed_at, queue or attempts"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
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

	payload := make([]DeadLetter, 0, len(records))

	for _, record := range records {
		payload = append(payload, convertDeadLetter(record))
	}

	response := DeadLettersResponse{
		Total:       total,
		Limit:       limit,
		Offset:      offset,
		DeadLetters: payload,
	}

	render.JSON(w, r, response)
}

// pageDeadLetters reads one page in the order the jobs failed.
func (a *API) pageDeadLetters(ctx context.Context, limit, offset int64, descending bool) ([]queue.DeadLetter, int64, error) {
	total, err := a.jobs.CountDead(ctx)

	if err != nil {
		return nil, 0, err
	}

	records, _, err := a.jobs.DeadLetters(ctx, queue.DeadLetterQuery{
		Limit:      int(limit),
		Skip:       int(offset),
		Descending: descending,
	})

	return records, total, err
}

// sortDeadLetters loads the first entries of the queue to sort them, the
// broker cannot order by anything else than the sequence.
func (a *API) sortDeadLetters(ctx context.Context, column string, limit, offset int64, descending bool) ([]queue.DeadLetter, int64, error) {
	all := []queue.DeadLetter{}
	cursor := uint64(0)

	for len(all) < maxSortedDeadLetters {
		page, next, err := a.jobs.DeadLetters(ctx, queue.DeadLetterQuery{
			Limit:  min(deadLetterPage, maxSortedDeadLetters-len(all)),
			Cursor: cursor,
		})

		if err != nil {
			return nil, 0, err
		}

		all = append(all, page...)

		if next == 0 {
			break
		}

		cursor = next
	}

	sort.SliceStable(all, func(i, j int) bool {
		var order int

		switch column {
		case "queue":
			order = strings.Compare(all[i].Queue, all[j].Queue)
		default:
			order = all[i].Attempts - all[j].Attempts
		}

		if order == 0 {
			order = cmp.Compare(all[i].Sequence, all[j].Sequence)
		}

		if descending {
			return order > 0
		}

		return order < 0
	})

	total := int64(len(all))
	start := min(offset, total)
	end := min(start+limit, total)

	return all[start:end], total, nil
}

// RetryDeadLetter implements the v1.ServerInterface.
func (a *API) RetryDeadLetter(w http.ResponseWriter, r *http.Request, sequence DeadLetterParam) {
	err := a.jobs.RetryDead(r.Context(), uint64(sequence))

	a.settleDeadLetter(w, r, err, "RetryDeadLetter", sequence, "Successfully queued dead letter again", "Failed to retry dead letter")
}

// DiscardDeadLetter implements the v1.ServerInterface.
func (a *API) DiscardDeadLetter(w http.ResponseWriter, r *http.Request, sequence DeadLetterParam) {
	err := a.jobs.DiscardDead(r.Context(), uint64(sequence))

	a.settleDeadLetter(w, r, err, "DiscardDeadLetter", sequence, "Successfully discarded dead letter", "Failed to discard dead letter")
}

func (a *API) settleDeadLetter(w http.ResponseWriter, r *http.Request, err error, action string, sequence DeadLetterParam, success, failure string) {
	if err != nil {
		if errors.Is(err, queue.ErrDeadLetterNotFound) {
			a.RenderNotify(w, r, Notification{
				Message: ToPtr("Failed to find dead letter"),
				Status:  ToPtr(http.StatusNotFound),
			})

			return
		}

		slog.Error(
			failure,
			slog.Any("error", err),
			slog.String("action", action),
			slog.Int64("sequence", sequence),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr(failure),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr(success),
		Status:  ToPtr(http.StatusOK),
	})
}

// convertDeadLetter maps a dead letter of the queue, which has no payload, to
// the API.
func convertDeadLetter(record queue.DeadLetter) DeadLetter {
	result := DeadLetter{
		Sequence: int64(record.Sequence),
		Queue:    record.Queue,
		Error:    record.Error,
		Attempts: record.Attempts,
		FailedAt: record.FailedAt,
		Size:     int64(record.Size),
	}

	if record.TraceID != "" {
		result.TraceID = ToPtr(record.TraceID)
	}

	if record.MessageID != "" {
		result.MessageID = ToPtr(record.MessageID)
	}

	return result
}
