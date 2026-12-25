package steps

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

const (
	greetingText = "Привет! Я JitLog — бот для бразильского джиу-джитсу 🥋\nКак тебя зовут?"
	askNameAgain = "Как тебя зовут?"
	nameTooLong  = "Слишком длинно 🤔\nНапиши имя покороче — максимум 64 символа."
)

// maxNameLength matches Telegram's own limit for a first name. The name
// goes into the profile screen and onto the share card, neither of which
// can fit an arbitrarily long one.
const maxNameLength = 64

type NameStep struct {
	bot  sender
	user user
}

func NewName(bot sender, user user) *NameStep {
	return &NameStep{bot: bot, user: user}
}

func (s *NameStep) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	if in.IsStartCmd {
		return s.bot.Send(ctx, in.ChatID, greetingText)
	}

	if !in.HasMessage {
		return s.bot.AnswerCallback(ctx, in.CallbackID)
	}

	name := strings.TrimSpace(in.Text)
	if name == "" {
		return s.bot.Send(ctx, in.ChatID, askNameAgain)
	}
	if utf8.RuneCountInString(name) > maxNameLength {
		return s.bot.Send(ctx, in.ChatID, nameTooLong)
	}

	u.Name = &name
	u.OnboardingStep = model.OnboardingStepAwaitingBelt

	if err := s.user.Update(ctx, u); err != nil {
		return fmt.Errorf("update user name: %w", err)
	}

	return s.bot.SendWithKeyboard(ctx, in.ChatID, beltQuestion, beltKeyboard())
}
