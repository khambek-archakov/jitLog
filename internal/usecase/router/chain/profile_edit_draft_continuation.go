package chain

import (
	"context"
	"errors"
	"fmt"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// profileEditDraftContinuation mirrors scheduleEditDraftContinuation for
// profile's own pending free-text edit (age). Continue only
// understands free text, so any callback closes the prompt (see abandons)
// and moves on — the prompt's own "❌ Отмена" button to the profile:*
// trigger, everything else to its own trigger.
type profileEditDraftContinuation struct {
	profile profile
	edits   profileEditDraft
}

func (h *profileEditDraftContinuation) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	draft, err := h.edits.GetEditDraftByUserID(ctx, u.ID)
	if errors.Is(err, model.ErrNotFound) {
		return model.ErrSkip
	}
	if err != nil {
		return fmt.Errorf("get profile edit draft: %w", err)
	}

	if abandons(in) {
		if err := h.edits.DeleteEditDraft(ctx, u.ID); err != nil {
			return fmt.Errorf("delete abandoned profile edit draft: %w", err)
		}

		return model.ErrSkip
	}

	return h.profile.Continue(ctx, u, draft, in)
}
