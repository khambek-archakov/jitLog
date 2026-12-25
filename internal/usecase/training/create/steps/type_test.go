package steps_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
	"github.com/khambek-archakov/jitLog/internal/usecase/training/create/steps"
)

// callbackTrainingTypeGi and callbackBack mirror steps' own private
// constants — black-box tests have to know the literal values.
const (
	callbackTrainingTypeGi = "training:type:gi"
	callbackBack           = "training:back"
)

func TestTypeStep_Handle(t *testing.T) {
	t.Parallel()

	const chatID int64 = 777

	tests := []struct {
		name    string
		d       *model.TrainingDraft
		in      dto.Input
		prepare func(
			sender *Mocksender,
			repo *MockdraftRepo,
		)
		expected func(t assert.TestingT, d *model.TrainingDraft, err error)
	}{
		{
			name:    "no callback — no-op",
			d:       &model.TrainingDraft{ID: 1, Step: model.TrainingDraftStepAwaitingType},
			in:      dto.Input{ChatID: chatID},
			prepare: func(sender *Mocksender, repo *MockdraftRepo) {},
			expected: func(t assert.TestingT, d *model.TrainingDraft, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "a text message gets the question again",
			d:    &model.TrainingDraft{ID: 1, Step: model.TrainingDraftStepAwaitingType},
			in:   dto.Input{ChatID: chatID, HasMessage: true, Text: "gi"},
			prepare: func(sender *Mocksender, repo *MockdraftRepo) {
				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, "Какой тип тренировки?", gomock.Any()).
					Return(nil)
			},
			expected: func(t assert.TestingT, d *model.TrainingDraft, err error) {
				assert.NoError(t, err)
				assert.Equal(t, model.TrainingDraftStepAwaitingType, d.Step)
			},
		},

		{
			name: "unknown callback is just acknowledged",
			d:    &model.TrainingDraft{ID: 1, Step: model.TrainingDraftStepAwaitingType},
			in:   dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "junk"},
			prepare: func(sender *Mocksender, repo *MockdraftRepo) {
				sender.EXPECT().
					AnswerCallback(gomock.Any(), "cb-1").
					Return(nil)
			},
			expected: func(t assert.TestingT, d *model.TrainingDraft, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "picking a type moves to duration",
			d:    &model.TrainingDraft{ID: 1, Step: model.TrainingDraftStepAwaitingType},
			in:   dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: callbackTrainingTypeGi},
			prepare: func(sender *Mocksender, repo *MockdraftRepo) {
				repo.EXPECT().
					UpdateDraft(gomock.Any(), gomock.Any()).
					Return(nil)

				sender.EXPECT().
					AnswerCallback(gomock.Any(), "cb-1").
					Return(nil)

				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, _ int64, _ string, keyboard dto.Keyboard) error {
						last := keyboard[len(keyboard)-1]
						require.Len(t, last, 2)
						assert.Equal(t, "Назад", last[0].Label)
						assert.Equal(t, "❌ Отмена", last[1].Label)
						assert.Equal(t, "training:cancel", last[1].Data)

						return nil
					})
			},
			expected: func(t assert.TestingT, d *model.TrainingDraft, err error) {
				assert.NoError(t, err)
				assert.Equal(t, model.TrainingTypeGi, d.TrainingType)
				assert.Equal(t, model.TrainingDraftStepAwaitingDuration, d.Step)
			},
		},

		{
			name: "back goes to date step, type untouched",
			d:    &model.TrainingDraft{ID: 1, Step: model.TrainingDraftStepAwaitingType},
			in:   dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: callbackBack},
			prepare: func(sender *Mocksender, repo *MockdraftRepo) {
				repo.EXPECT().
					UpdateDraft(gomock.Any(), gomock.Any()).
					Return(nil)

				sender.EXPECT().
					AnswerCallback(gomock.Any(), "cb-1").
					Return(nil)

				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, gomock.Any(), gomock.Any()).
					Return(nil)
			},
			expected: func(t assert.TestingT, d *model.TrainingDraft, err error) {
				assert.NoError(t, err)
				assert.Equal(t, model.TrainingDraftStepAwaitingDate, d.Step)
				assert.Equal(t, model.TrainingTypeNone, d.TrainingType)
			},
		},

		{
			name: "failed to persist type",
			d:    &model.TrainingDraft{ID: 1, Step: model.TrainingDraftStepAwaitingType},
			in:   dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: callbackTrainingTypeGi},
			prepare: func(sender *Mocksender, repo *MockdraftRepo) {
				repo.EXPECT().
					UpdateDraft(gomock.Any(), gomock.Any()).
					Return(errors.New("fail"))
			},
			expected: func(t assert.TestingT, d *model.TrainingDraft, err error) {
				assert.Error(t, err)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)

			mockSender := NewMocksender(ctrl)
			mockRepo := NewMockdraftRepo(ctrl)

			tc.prepare(mockSender, mockRepo)

			step := steps.NewType(mockSender, mockRepo)

			err := step.Handle(context.Background(), &model.User{ID: 42}, tc.d, tc.in)

			tc.expected(t, tc.d, err)
		})
	}
}
