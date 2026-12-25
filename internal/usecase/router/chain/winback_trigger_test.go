package chain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

func TestWinbackTrigger(t *testing.T) {
	t.Parallel()

	const userID, chatID int64 = 42, 777

	u := &model.User{ID: userID, OnboardingStep: model.OnboardingStepCompleted}

	t.Run("winback:* delegates to winback.Handle", func(t *testing.T) {
		t.Parallel()

		in := dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "winback:hi"}

		err := run(t, u, in, func(m mocks) {
			m.winback.EXPECT().
				Handle(gomock.Any(), u, in).
				Return(nil)
		})

		assert.NoError(t, err)
	})

	t.Run("before onboarding is finished the pending question is asked again", func(t *testing.T) {
		t.Parallel()

		newcomer := &model.User{ID: userID, OnboardingStep: model.OnboardingStepAwaitingAge}
		in := dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "winback:hi"}

		err := run(t, newcomer, in, func(m mocks) {
			handled := m.winback.EXPECT().
				Handle(gomock.Any(), newcomer, in).
				Return(nil)

			m.onboarding.EXPECT().
				Handle(gomock.Any(), newcomer, dto.Input{ChatID: chatID, IsStartCmd: true, HasMessage: true, Text: "/start"}).
				After(handled).
				Return(nil)
		})

		assert.NoError(t, err)
	})

	t.Run("any other callback skips to the fallback", func(t *testing.T) {
		t.Parallel()

		in := dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "junk"}

		err := run(t, u, in, func(m mocks) {
			noActiveDrafts(m, userID)

			// Reaching onboarding (as the chain's last link) is what proves
			// this link skipped.
			m.onboarding.EXPECT().
				Handle(gomock.Any(), u, in).
				Return(nil)
		})

		assert.NoError(t, err)
	})
}
