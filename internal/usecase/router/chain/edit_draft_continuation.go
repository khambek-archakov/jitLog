package chain

import (
	"context"
	"errors"
	"fmt"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// editDraftContinuation mirrors draftContinuation for update's own pending
// free-text edit (duration's "Другое" or notes). Continue only
// understands free text, so any callback closes the prompt (see abandons)
// and moves on — the prompt's own "❌ Отмена" button to training's own
// training:edit:* trigger, everything else to its own trigger.
type editDraftContinuation struct {
	update trainingUpdate
	edits  trainingEditDraft
}

func (h *editDraftContinuation) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	draft, err := h.edits.GetEditDraftByUserID(ctx, u.ID)
	if errors.Is(err, model.ErrNotFound) {
		return model.ErrSkip
	}
	if err != nil {
		return fmt.Errorf("get training edit draft: %w", err)
	}

	if abandons(in) {
		if err := h.edits.DeleteEditDraft(ctx, u.ID); err != nil {
			return fmt.Errorf("delete abandoned training edit draft: %w", err)
		}

		return model.ErrSkip
	}

	return h.update.Continue(ctx, draft, in)
}
