package chain

import (
	"context"
	"strings"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

const callbackWinbackPrefix = "winback:"

// winbackTrigger covers the two buttons on whatever standalone winback
// message internal/usecase/winback's own ticker sent — the only
// winback:*-prefixed callback that ever reaches the bot.
//
// It runs ahead of onboardingGate. For a user who never finished
// onboarding, winback.Handle does its own part (the keyboard, the decline)
// but shows no menu, and the pending onboarding question is asked again
// instead — the same thing /start does for them.
type winbackTrigger struct {
	winback    winback
	onboarding onboarding
}

func (h *winbackTrigger) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	if !in.HasCallback || !strings.HasPrefix(in.CallbackData, callbackWinbackPrefix) {
		return model.ErrSkip
	}

	if err := h.winback.Handle(ctx, u, in); err != nil {
		return err
	}

	if u.OnboardingStep == model.OnboardingStepCompleted {
		return nil
	}

	return h.onboarding.Handle(ctx, u, dto.Input{
		TelegramID: in.TelegramID, ChatID: in.ChatID, IsStartCmd: true, HasMessage: true, Text: "/start",
	})
}
