package chain

import (
	"context"
	"errors"
	"fmt"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// competitionEditDraftContinuation mirrors profileEditDraftContinuation for
// update's own pending free-text edit — unlike training/schedule, every
// field here (title, date, end date, city, url, result) goes through this
// path, not just a couple of leaves. Continue only understands free text,
// so any callback closes the prompt (see abandons) and moves on — the
// prompt's own "❌ Отмена" button to competition's own competition:edit:*
// trigger, everything else to its own trigger.
type competitionEditDraftContinuation struct {
	update competitionUpdate
	edits  competitionEditDraft
}

func (h *competitionEditDraftContinuation) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	draft, err := h.edits.GetEditDraftByUserID(ctx, u.ID)
	if errors.Is(err, model.ErrNotFound) {
		return model.ErrSkip
	}
	if err != nil {
		return fmt.Errorf("get user competition edit draft: %w", err)
	}

	if abandons(in) {
		if err := h.edits.DeleteEditDraft(ctx, u.ID); err != nil {
			return fmt.Errorf("delete abandoned user competition edit draft: %w", err)
		}

		return model.ErrSkip
	}

	return h.update.Continue(ctx, u, draft, in)
}
