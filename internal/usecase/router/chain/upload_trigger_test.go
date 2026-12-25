package chain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

func TestUploadTrigger(t *testing.T) {
	t.Parallel()

	const userID, chatID int64 = 42, 777

	u := &model.User{ID: userID, OnboardingStep: model.OnboardingStepCompleted}
	in := dto.Input{ChatID: chatID, HasMessage: true, Document: &dto.Document{FileID: "f-1", Name: "page.html"}}

	t.Run("a file goes to the import without touching any open dialog", func(t *testing.T) {
		t.Parallel()

		err := run(t, u, in, func(m mocks) {
			// No draft lookups expected at all: a dialog must neither get
			// the file as its answer nor be dropped because of it.
			m.competitionUpload.EXPECT().Handle(gomock.Any(), u, in).Return(nil)
		})

		assert.NoError(t, err)
	})

	t.Run("a file that isn't the admin's goes on like any other message", func(t *testing.T) {
		t.Parallel()

		err := run(t, u, in, func(m mocks) {
			m.competitionUpload.EXPECT().Handle(gomock.Any(), u, in).Return(model.ErrSkip)
			noActiveDrafts(m, userID)
			m.onboarding.EXPECT().Handle(gomock.Any(), u, in).Return(nil)
		})

		assert.NoError(t, err)
	})
}
