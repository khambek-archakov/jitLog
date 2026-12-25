package chain_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// draftDialog is one of the bot's open-ended dialogs: how its draft is
// found, dropped and continued.
type draftDialog struct {
	name     string
	active   func(m mocks, userID int64)
	drop     func(m mocks, userID int64, err error)
	resume   func(m mocks)
	ownData  []string // buttons that belong to the dialog, if it has any
	freeText bool     // only ever waits for text — has no buttons of its own
}

func draftDialogs() []draftDialog {
	return []draftDialog{
		{
			name: "training",
			active: func(m mocks, userID int64) {
				m.drafts.EXPECT().GetDraftByUserID(gomock.Any(), userID).Return(&model.TrainingDraft{UserID: userID}, nil)
			},
			drop: func(m mocks, userID int64, err error) {
				m.drafts.EXPECT().DeleteDraft(gomock.Any(), userID).Return(err)
			},
			resume: func(m mocks) {
				m.create.EXPECT().Continue(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
			},
			ownData: []string{
				"training:date:today", "training:type:gi", "training:duration:90", "training:back", "training:cancel",
			},
		},
		{
			name: "training edit",
			active: func(m mocks, userID int64) {
				m.edits.EXPECT().GetEditDraftByUserID(gomock.Any(), userID).Return(&model.TrainingEditDraft{UserID: userID}, nil)
			},
			drop: func(m mocks, userID int64, err error) {
				m.edits.EXPECT().DeleteEditDraft(gomock.Any(), userID).Return(err)
			},
			freeText: true,
		},
		{
			name: "schedule",
			active: func(m mocks, userID int64) {
				m.scheduleDrafts.EXPECT().GetDraftByUserID(gomock.Any(), userID).Return(&model.ScheduleDraft{UserID: userID}, nil)
			},
			drop: func(m mocks, userID int64, err error) {
				m.scheduleDrafts.EXPECT().DeleteDraft(gomock.Any(), userID).Return(err)
			},
			resume: func(m mocks) {
				m.scheduleCreate.EXPECT().Continue(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
			},
			ownData: []string{"schedule:draft:day:1", "schedule:draft:back", "schedule:draft:cancel"},
		},
		{
			name: "schedule edit",
			active: func(m mocks, userID int64) {
				m.scheduleEdits.EXPECT().GetEditDraftByUserID(gomock.Any(), userID).Return(&model.ScheduleEditDraft{UserID: userID}, nil)
			},
			drop: func(m mocks, userID int64, err error) {
				m.scheduleEdits.EXPECT().DeleteEditDraft(gomock.Any(), userID).Return(err)
			},
			freeText: true,
		},
		{
			name: "profile edit",
			active: func(m mocks, userID int64) {
				m.profileEdits.EXPECT().GetEditDraftByUserID(gomock.Any(), userID).Return(&model.ProfileEditDraft{UserID: userID}, nil)
			},
			drop: func(m mocks, userID int64, err error) {
				m.profileEdits.EXPECT().DeleteEditDraft(gomock.Any(), userID).Return(err)
			},
			freeText: true,
		},
		{
			name: "competition",
			active: func(m mocks, userID int64) {
				m.competitionDrafts.EXPECT().
					GetDraftByUserID(gomock.Any(), userID).
					Return(&model.UserCompetitionDraft{UserID: userID}, nil)
			},
			drop: func(m mocks, userID int64, err error) {
				m.competitionDrafts.EXPECT().DeleteDraft(gomock.Any(), userID).Return(err)
			},
			resume: func(m mocks) {
				m.competitionCreate.EXPECT().Continue(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
			},
			ownData: []string{"competition:draft:back", "competition:draft:cancel"},
		},
		{
			name: "competition edit",
			active: func(m mocks, userID int64) {
				m.competitionEdits.EXPECT().
					GetEditDraftByUserID(gomock.Any(), userID).
					Return(&model.UserCompetitionEditDraft{UserID: userID}, nil)
			},
			drop: func(m mocks, userID int64, err error) {
				m.competitionEdits.EXPECT().DeleteEditDraft(gomock.Any(), userID).Return(err)
			},
			freeText: true,
		},
		{
			name: "merge",
			active: func(m mocks, userID int64) {
				m.competitionMerges.EXPECT().
					GetMergeDraftByUserID(gomock.Any(), userID).
					Return(&model.CompetitionMergeDraft{UserID: userID, PendingCompetitionID: 55}, nil)
			},
			drop: func(m mocks, userID int64, err error) {
				m.competitionMerges.EXPECT().DeleteMergeDraft(gomock.Any(), userID).Return(err)
			},
			freeText: true,
		},
		{
			name: "catalog city",
			active: func(m mocks, userID int64) {
				m.catalogCities.EXPECT().GetCityDraftByUserID(gomock.Any(), userID).Return(&model.CatalogCityDraft{UserID: userID}, nil)
			},
			drop: func(m mocks, userID int64, err error) {
				m.catalogCities.EXPECT().DeleteCityDraft(gomock.Any(), userID).Return(err)
			},
			freeText: true,
		},
	}
}

// A user can walk away from a half-finished dialog at any moment. Whatever
// they tap next must do its own job, and the dialog must not come back.
func TestAbandonedDialog(t *testing.T) {
	t.Parallel()

	const userID, chatID int64 = 42, 777

	u := &model.User{ID: userID, OnboardingStep: model.OnboardingStepCompleted}
	button := dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "profile:show"}
	start := dto.Input{ChatID: chatID, HasMessage: true, IsStartCmd: true, Text: "/start"}

	for _, d := range draftDialogs() {
		t.Run(d.name+": a button of another screen drops the draft and works", func(t *testing.T) {
			t.Parallel()

			err := run(t, u, button, func(m mocks) {
				noActiveDraftsExcept(m, userID, d.name)
				d.active(m, userID)
				d.drop(m, userID, nil)
				m.profile.EXPECT().Handle(gomock.Any(), u, button).Return(nil)
			})

			assert.NoError(t, err)
		})

		t.Run(d.name+": /start drops the draft and shows the menu", func(t *testing.T) {
			t.Parallel()

			err := run(t, u, start, func(m mocks) {
				noActiveDraftsExcept(m, userID, d.name)
				d.active(m, userID)
				d.drop(m, userID, nil)
				m.onboarding.EXPECT().Handle(gomock.Any(), u, start).Return(nil)
			})

			assert.NoError(t, err)
		})

		t.Run(d.name+": failing to drop the draft stops the chain", func(t *testing.T) {
			t.Parallel()

			fail := errors.New("fail")

			err := run(t, u, start, func(m mocks) {
				d.active(m, userID)
				d.drop(m, userID, fail)

				// The dialogs checked before this one were not open.
				allowNoDrafts(m, userID, d.name)
			})

			assert.ErrorIs(t, err, fail)
		})

		for _, data := range d.ownData {
			t.Run(d.name+": its own button "+data+" continues it", func(t *testing.T) {
				t.Parallel()

				in := dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: data}

				err := run(t, u, in, func(m mocks) {
					d.active(m, userID)
					d.resume(m)
					allowNoDrafts(m, userID, d.name)
				})

				assert.NoError(t, err)
			})
		}

		assert.NotEqual(t, d.freeText, len(d.ownData) > 0, "%s: either free text or buttons", d.name)
	}
}
