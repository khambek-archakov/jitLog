package chain

import (
	"context"
	"errors"
	"fmt"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// trainingDialogPrefixes are the create wizard's own buttons (see
// internal/usecase/training/create). "menu:add_training" is deliberately
// not one of them: tapping it again starts over.
var trainingDialogPrefixes = []string{
	"training:date:", "training:type:", "training:duration:", "training:back", "training:cancel",
}

// draftContinuation hands off to create.Continue for as long as the user
// has an in-progress training_draft — a DB lookup, not a callback match —
// and hasn't left the dialog (see abandons).
type draftContinuation struct {
	create trainingCreate
	drafts trainingDraft
}

func (h *draftContinuation) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	draft, err := h.drafts.GetDraftByUserID(ctx, u.ID)
	if errors.Is(err, model.ErrNotFound) {
		return model.ErrSkip
	}
	if err != nil {
		return fmt.Errorf("get training draft: %w", err)
	}

	if abandons(in, trainingDialogPrefixes...) {
		if err := h.drafts.DeleteDraft(ctx, u.ID); err != nil {
			return fmt.Errorf("delete abandoned training draft: %w", err)
		}

		return model.ErrSkip
	}

	return h.create.Continue(ctx, u, draft, in)
}
