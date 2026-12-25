package chain

import (
	"context"
	"errors"
	"fmt"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// scheduleEditDraftContinuation mirrors editDraftContinuation for
// schedule/update's own pending free-text edit (time's and duration's
// "Другое"). Continue only understands free text, so any callback closes
// the prompt (see abandons) and moves on — the prompt's own "❌ Отмена"
// button to schedule's own schedule:edit:* trigger, everything else to its
// own trigger.
type scheduleEditDraftContinuation struct {
	update scheduleUpdate
	edits  scheduleEditDraft
}

func (h *scheduleEditDraftContinuation) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	draft, err := h.edits.GetEditDraftByUserID(ctx, u.ID)
	if errors.Is(err, model.ErrNotFound) {
		return model.ErrSkip
	}
	if err != nil {
		return fmt.Errorf("get schedule edit draft: %w", err)
	}

	if abandons(in) {
		if err := h.edits.DeleteEditDraft(ctx, u.ID); err != nil {
			return fmt.Errorf("delete abandoned schedule edit draft: %w", err)
		}

		return model.ErrSkip
	}

	return h.update.Continue(ctx, draft, in)
}
