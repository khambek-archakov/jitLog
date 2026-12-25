package chain_test

import (
	"context"
	"testing"

	"go.uber.org/mock/gomock"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
	"github.com/khambek-archakov/jitLog/internal/usecase/router/chain"
)

// Shared test infrastructure for every link's own *_test.go file in this
// package — each link is tested by walking the real, fully assembled
// chain.New(...).Handle(...) rather than constructing the (unexported) link
// type directly. gomock's strict expectations give the isolation this
// needs: a mock call that shouldn't happen (because the link under test
// was supposed to skip, or supposed to stop) fails the test immediately as
// an unexpected call.

type mocks struct {
	onboarding     *Mockonboarding
	create         *MocktrainingCreate
	info           *MocktrainingInfo
	history        *MocktrainingHistory
	update         *MocktrainingUpdate
	delete         *MocktrainingDelete
	stats          *MocktrainingStats
	profile        *Mockprofile
	scheduleCreate *MockscheduleCreate
	scheduleList   *MockscheduleList
	scheduleInfo   *MockscheduleInfo
	scheduleUpdate *MockscheduleUpdate
	scheduleDelete *MockscheduleDelete
	drafts         *MocktrainingDraft
	edits          *MocktrainingEditDraft
	scheduleDrafts *MockscheduleDraft
	scheduleEdits  *MockscheduleEditDraft
	profileEdits   *MockprofileEditDraft

	competitionCreate   *MockcompetitionCreate
	competitionList     *MockcompetitionList
	competitionHistory  *MockcompetitionHistory
	competitionInfo     *MockcompetitionInfo
	competitionUpdate   *MockcompetitionUpdate
	competitionDelete   *MockcompetitionDelete
	competitionSubmit   *MockcompetitionSubmit
	competitionModerate *MockcompetitionModerate
	competitionUpload   *MockcompetitionUpload
	competitionDrafts   *MockcompetitionDraft
	competitionEdits    *MockcompetitionEditDraft
	competitionMerges   *MockcompetitionMergeDraft

	catalogList   *MockcatalogList
	catalogInfo   *MockcatalogInfo
	catalogAdd    *MockcatalogAdd
	catalogCities *MockcatalogCityDraft

	reminder *MockreminderDisable
	winback  *Mockwinback
}

// noActiveDrafts stubs every draft lookup to "none in progress" — the shared
// setup every case reaching the callback-prefix triggers needs.
func noActiveDrafts(m mocks, userID int64) {
	noActiveDraftsExcept(m, userID, "")
}

// noActiveDraftsExcept is noActiveDrafts leaving out one dialog, named the
// way draftDialogs names it, for the caller to stub itself.
func noActiveDraftsExcept(m mocks, userID int64, except string) {
	for name, lookup := range draftLookups(m, userID) {
		if name != except {
			lookup()
		}
	}
}

// allowNoDrafts is noActiveDraftsExcept for a walk that stops at the one
// open dialog: lookups of the dialogs after it never happen.
func allowNoDrafts(m mocks, userID int64, except string) {
	for name, lookup := range draftLookups(m, userID) {
		if name != except {
			lookup().AnyTimes()
		}
	}
}

func draftLookups(m mocks, userID int64) map[string]func() *gomock.Call {
	return map[string]func() *gomock.Call{
		"training": func() *gomock.Call {
			return m.drafts.EXPECT().GetDraftByUserID(gomock.Any(), userID).Return(nil, model.ErrNotFound)
		},
		"training edit": func() *gomock.Call {
			return m.edits.EXPECT().GetEditDraftByUserID(gomock.Any(), userID).Return(nil, model.ErrNotFound)
		},
		"schedule": func() *gomock.Call {
			return m.scheduleDrafts.EXPECT().GetDraftByUserID(gomock.Any(), userID).Return(nil, model.ErrNotFound)
		},
		"schedule edit": func() *gomock.Call {
			return m.scheduleEdits.EXPECT().GetEditDraftByUserID(gomock.Any(), userID).Return(nil, model.ErrNotFound)
		},
		"profile edit": func() *gomock.Call {
			return m.profileEdits.EXPECT().GetEditDraftByUserID(gomock.Any(), userID).Return(nil, model.ErrNotFound)
		},
		"competition": func() *gomock.Call {
			return m.competitionDrafts.EXPECT().GetDraftByUserID(gomock.Any(), userID).Return(nil, model.ErrNotFound)
		},
		"competition edit": func() *gomock.Call {
			return m.competitionEdits.EXPECT().GetEditDraftByUserID(gomock.Any(), userID).Return(nil, model.ErrNotFound)
		},
		"merge": func() *gomock.Call {
			return m.competitionMerges.EXPECT().GetMergeDraftByUserID(gomock.Any(), userID).Return(nil, model.ErrNotFound)
		},
		"catalog city": func() *gomock.Call {
			return m.catalogCities.EXPECT().GetCityDraftByUserID(gomock.Any(), userID).Return(nil, model.ErrNotFound)
		},
	}
}

// run builds a fresh mock set, lets prepare set expectations on it, then
// calls the real Chain.Handle against u/in and returns the outcome —
// exactly what Router itself now does, no separate walking loop reimplemented
// here (Chain.Handle owns that).
func run(t *testing.T, u *model.User, in dto.Input, prepare func(m mocks)) error {
	t.Helper()

	ctrl := gomock.NewController(t)

	m := mocks{
		onboarding:     NewMockonboarding(ctrl),
		create:         NewMocktrainingCreate(ctrl),
		info:           NewMocktrainingInfo(ctrl),
		history:        NewMocktrainingHistory(ctrl),
		update:         NewMocktrainingUpdate(ctrl),
		delete:         NewMocktrainingDelete(ctrl),
		stats:          NewMocktrainingStats(ctrl),
		profile:        NewMockprofile(ctrl),
		scheduleCreate: NewMockscheduleCreate(ctrl),
		scheduleList:   NewMockscheduleList(ctrl),
		scheduleInfo:   NewMockscheduleInfo(ctrl),
		scheduleUpdate: NewMockscheduleUpdate(ctrl),
		scheduleDelete: NewMockscheduleDelete(ctrl),
		drafts:         NewMocktrainingDraft(ctrl),
		edits:          NewMocktrainingEditDraft(ctrl),
		scheduleDrafts: NewMockscheduleDraft(ctrl),
		scheduleEdits:  NewMockscheduleEditDraft(ctrl),
		profileEdits:   NewMockprofileEditDraft(ctrl),

		competitionCreate:   NewMockcompetitionCreate(ctrl),
		competitionList:     NewMockcompetitionList(ctrl),
		competitionHistory:  NewMockcompetitionHistory(ctrl),
		competitionInfo:     NewMockcompetitionInfo(ctrl),
		competitionUpdate:   NewMockcompetitionUpdate(ctrl),
		competitionDelete:   NewMockcompetitionDelete(ctrl),
		competitionSubmit:   NewMockcompetitionSubmit(ctrl),
		competitionModerate: NewMockcompetitionModerate(ctrl),
		competitionUpload:   NewMockcompetitionUpload(ctrl),
		competitionDrafts:   NewMockcompetitionDraft(ctrl),
		competitionEdits:    NewMockcompetitionEditDraft(ctrl),
		competitionMerges:   NewMockcompetitionMergeDraft(ctrl),

		catalogList:   NewMockcatalogList(ctrl),
		catalogInfo:   NewMockcatalogInfo(ctrl),
		catalogAdd:    NewMockcatalogAdd(ctrl),
		catalogCities: NewMockcatalogCityDraft(ctrl),

		reminder: NewMockreminderDisable(ctrl),
		winback:  NewMockwinback(ctrl),
	}

	prepare(m)

	c := chain.New(chain.Dependencies{
		Onboarding:        m.onboarding,
		TrainingCreate:    m.create,
		TrainingInfo:      m.info,
		TrainingHistory:   m.history,
		TrainingUpdate:    m.update,
		TrainingDelete:    m.delete,
		TrainingStats:     m.stats,
		Profile:           m.profile,
		ScheduleCreate:    m.scheduleCreate,
		ScheduleList:      m.scheduleList,
		ScheduleInfo:      m.scheduleInfo,
		ScheduleUpdate:    m.scheduleUpdate,
		ScheduleDelete:    m.scheduleDelete,
		TrainingDraft:     m.drafts,
		TrainingEditDraft: m.edits,
		ScheduleDraft:     m.scheduleDrafts,
		ScheduleEditDraft: m.scheduleEdits,
		ProfileEditDraft:  m.profileEdits,

		CompetitionCreate:     m.competitionCreate,
		CompetitionList:       m.competitionList,
		CompetitionHistory:    m.competitionHistory,
		CompetitionInfo:       m.competitionInfo,
		CompetitionUpdate:     m.competitionUpdate,
		CompetitionDelete:     m.competitionDelete,
		CompetitionSubmit:     m.competitionSubmit,
		CompetitionModerate:   m.competitionModerate,
		CompetitionUpload:     m.competitionUpload,
		CompetitionDraft:      m.competitionDrafts,
		CompetitionEditDraft:  m.competitionEdits,
		CompetitionMergeDraft: m.competitionMerges,

		CatalogList:      m.catalogList,
		CatalogInfo:      m.catalogInfo,
		CatalogAdd:       m.catalogAdd,
		CatalogCityDraft: m.catalogCities,

		ReminderDisable: m.reminder,
		Winback:         m.winback,
	})

	return c.Handle(context.Background(), u, in)
}
