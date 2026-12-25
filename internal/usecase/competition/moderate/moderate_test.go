package moderate_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/moderate"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

const (
	adminTelegramID int64 = 1001
	chatID          int64 = 777
	messageID       int64 = 555
)

func adminUser() *model.User {
	return &model.User{ID: 1, TelegramID: adminTelegramID}
}

func TestUseCase_Handle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		u        *model.User
		in       dto.Input
		prepare  func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo)
		expected func(t assert.TestingT, err error)
	}{
		{
			name:    "no callback — no-op",
			u:       adminUser(),
			in:      dto.Input{ChatID: chatID},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "non-admin gets no access",
			u:    &model.User{ID: 2, TelegramID: 2222},
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:55:approve",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				sender.EXPECT().AnswerCallbackWithText(gomock.Any(), "cb-1", "Нет доступа.").Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "malformed id is just acknowledged",
			u:    adminUser(),
			in:   dto.Input{ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:bogus"},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "approve notifies every owner and marks the message done",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, MessageID: int(messageID), HasCallback: true, CallbackID: "cb-1",
				CallbackData: "competition:moderate:55:approve",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().SetCompetitionStatus(gomock.Any(), int64(55), model.CompetitionStatusPublished).Return(true, nil)
				repo.EXPECT().ListOwnersByCompetitionID(gomock.Any(), int64(55)).Return([]int64{10, 11}, nil)

				users.EXPECT().GetByID(gomock.Any(), int64(10)).Return(&model.User{ID: 10, TelegramID: 100}, nil)
				users.EXPECT().GetByID(gomock.Any(), int64(11)).Return(&model.User{ID: 11, TelegramID: 110}, nil)

				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), int64(100), "✅ Соревнование опубликовано в каталоге!", gomock.Any()).
					DoAndReturn(func(_ context.Context, _ int64, _ string, kb dto.Keyboard) error {
						assert.Equal(t, "competition:list", kb[0][0].Data)

						return nil
					})
				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), int64(110), "✅ Соревнование опубликовано в каталоге!", gomock.Any()).
					Return(nil)

				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				sender.EXPECT().EditMessageWithKeyboard(gomock.Any(), chatID, int(messageID), "✅ Одобрено.", gomock.Any()).Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "approving an already-moderated entry is a silent no-op",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:55:approve",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().SetCompetitionStatus(gomock.Any(), int64(55), model.CompetitionStatusPublished).Return(false, nil)
				sender.EXPECT().AnswerCallbackWithText(gomock.Any(), "cb-1", "Уже обработано.").Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "reject notifies owners too",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, MessageID: int(messageID), HasCallback: true, CallbackID: "cb-1",
				CallbackData: "competition:moderate:55:reject",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().SetCompetitionStatus(gomock.Any(), int64(55), model.CompetitionStatusRejected).Return(true, nil)
				repo.EXPECT().ListOwnersByCompetitionID(gomock.Any(), int64(55)).Return([]int64{10}, nil)
				users.EXPECT().GetByID(gomock.Any(), int64(10)).Return(&model.User{ID: 10, TelegramID: 100}, nil)
				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), int64(100), "❌ Соревнование отклонено модератором.", gomock.Any()).
					Return(nil)
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				sender.EXPECT().EditMessageWithKeyboard(gomock.Any(), chatID, int(messageID), "❌ Отклонено.", gomock.Any()).Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "dup sets the merge draft and prompts for a search term",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:55:dup",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().SetMergeDraft(gomock.Any(), int64(1), int64(55)).Return(nil)
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, gomock.Any(), dto.Keyboard{
						dto.Row(dto.Button{Label: "❌ Отмена", Data: "competition:moderate:55:dup_cancel"}),
					}).
					Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "cancelling the duplicate search drops the draft",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, MessageID: int(messageID), HasCallback: true, CallbackID: "cb-1",
				CallbackData: "competition:moderate:55:dup_cancel",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().DeleteMergeDraft(gomock.Any(), int64(1)).Return(nil)
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				sender.EXPECT().
					EditMessageWithKeyboard(gomock.Any(), chatID, int(messageID), "Поиск дубля отменён.", gomock.Nil()).
					Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "an owner who blocked the bot doesn't stop the others or the admin's own reply",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, MessageID: int(messageID), HasCallback: true, CallbackID: "cb-1",
				CallbackData: "competition:moderate:55:approve",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().SetCompetitionStatus(gomock.Any(), int64(55), model.CompetitionStatusPublished).Return(true, nil)
				repo.EXPECT().ListOwnersByCompetitionID(gomock.Any(), int64(55)).Return([]int64{10, 11, 12}, nil)

				users.EXPECT().GetByID(gomock.Any(), int64(10)).Return(&model.User{ID: 10, TelegramID: 100}, nil)
				users.EXPECT().GetByID(gomock.Any(), int64(11)).Return(nil, errors.New("fail"))
				users.EXPECT().GetByID(gomock.Any(), int64(12)).Return(&model.User{ID: 12, TelegramID: 120}, nil)

				sender.EXPECT().SendWithKeyboard(gomock.Any(), int64(100), gomock.Any(), gomock.Any()).Return(model.ErrUserBlockedBot)
				sender.EXPECT().SendWithKeyboard(gomock.Any(), int64(120), gomock.Any(), gomock.Any()).Return(nil)

				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				sender.EXPECT().EditMessageWithKeyboard(gomock.Any(), chatID, int(messageID), "✅ Одобрено.", gomock.Any()).Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "merge repoints owners and deletes the draft",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, MessageID: int(messageID), HasCallback: true, CallbackID: "cb-1",
				CallbackData: "competition:moderate:55:merge:60",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().ListOwnersByCompetitionID(gomock.Any(), int64(55)).Return([]int64{10}, nil)
				repo.EXPECT().MergeCompetition(gomock.Any(), int64(55), int64(60)).Return(true, nil)
				repo.EXPECT().DeleteMergeDraft(gomock.Any(), int64(1)).Return(nil)
				users.EXPECT().GetByID(gomock.Any(), int64(10)).Return(&model.User{ID: 10, TelegramID: 100}, nil)
				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), int64(100), "Это соревнование уже есть в каталоге, я добавил его к существующему.", gomock.Any()).
					Return(nil)
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				sender.EXPECT().
					EditMessageWithKeyboard(gomock.Any(), chatID, int(messageID), "🔗 Объединено с существующим соревнованием.", gomock.Any()).
					Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "merging an already-merged pending entry is a silent no-op",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:55:merge:60",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().ListOwnersByCompetitionID(gomock.Any(), int64(55)).Return(nil, nil)
				repo.EXPECT().MergeCompetition(gomock.Any(), int64(55), int64(60)).Return(false, nil)
				sender.EXPECT().AnswerCallbackWithText(gomock.Any(), "cb-1", "Уже обработано.").Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "malformed merge target is just acknowledged",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:55:merge:bogus",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "failed to set status",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:55:approve",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().SetCompetitionStatus(gomock.Any(), int64(55), model.CompetitionStatusPublished).
					Return(false, errors.New("fail"))
			},
			expected: func(t assert.TestingT, err error) {
				assert.Error(t, err)
			},
		},

		{
			name: "approve all publishes every pending unauthored competition",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, MessageID: int(messageID), HasCallback: true, CallbackID: "cb-1",
				CallbackData: "competition:moderate:ajp:approve_all",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				pending := []*model.Competition{{ID: 70}, {ID: 71}}
				repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return(pending, nil)
				repo.EXPECT().SetCompetitionStatus(gomock.Any(), int64(70), model.CompetitionStatusPublished).Return(true, nil)
				repo.EXPECT().SetCompetitionStatus(gomock.Any(), int64(71), model.CompetitionStatusPublished).Return(false, nil)

				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				sender.EXPECT().
					EditMessageWithKeyboard(gomock.Any(), chatID, int(messageID), "✅ Одобрено 1 соревнований.", gomock.Any()).
					Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "review from the start shows the first one with a Следующее button",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:ajp:review:0",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				date := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
				city := "Москва"
				pending := []*model.Competition{{ID: 70, Title: "Moscow Open", Date: date, City: &city}}
				repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return(pending, nil)

				url := "https://ajptour.com/en/event/70"
				repo.EXPECT().GetPrimarySourceURL(gomock.Any(), int64(70)).Return(&url, nil)

				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)

				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, _ int64, text string, kb dto.Keyboard) error {
						assert.Contains(t, text, "Moscow Open")
						assert.Contains(t, text, url)

						require.Len(t, kb, 3)
						assert.Equal(t, "competition:moderate:70:approve:next", kb[0][0].Data)
						assert.Equal(t, "competition:moderate:70:reject:next", kb[0][1].Data)
						assert.Equal(t, "competition:moderate:70:dup", kb[1][0].Data)
						assert.Equal(t, "competition:moderate:ajp:review:70", kb[2][0].Data)

						return nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "review goes on from the one it showed last, even if that one is gone",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:ajp:review:70",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)

				pending := []*model.Competition{{ID: 69, Title: "Earlier"}, {ID: 71, Title: "Next"}, {ID: 72, Title: "Later"}}
				repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return(pending, nil)
				repo.EXPECT().GetPrimarySourceURL(gomock.Any(), int64(71)).Return(nil, nil)

				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, _ int64, text string, kb dto.Keyboard) error {
						assert.Contains(t, text, "Next")
						assert.Equal(t, "competition:moderate:ajp:review:71", kb[2][0].Data)

						return nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "review past the end tells how many were left undecided",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:ajp:review:70",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return([]*model.Competition{{ID: 69}, {ID: 70}}, nil)
				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, "Это было последнее. Без решения осталось: 2.", dto.Keyboard{
						dto.Row(dto.Button{Label: "👀 Смотреть с начала", Data: "competition:moderate:ajp:review:0"}),
					}).
					Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "review with nothing pending",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:ajp:review:0",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return(nil, nil)
				sender.EXPECT().Send(gomock.Any(), chatID, "Больше нет соревнований на проверке.").Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "a decision made in the review brings up the next one",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, MessageID: int(messageID), HasCallback: true, CallbackID: "cb-1",
				CallbackData: "competition:moderate:70:reject:next",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().SetCompetitionStatus(gomock.Any(), int64(70), model.CompetitionStatusRejected).Return(true, nil)
				repo.EXPECT().ListOwnersByCompetitionID(gomock.Any(), int64(70)).Return(nil, nil)
				repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return([]*model.Competition{{ID: 71, Title: "Next"}}, nil)
				repo.EXPECT().GetPrimarySourceURL(gomock.Any(), int64(71)).Return(nil, nil)

				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)

				decided := sender.EXPECT().
					EditMessageWithKeyboard(gomock.Any(), chatID, int(messageID), "❌ Отклонено.", gomock.Any()).
					Return(nil)
				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, gomock.Any(), gomock.Any()).
					After(decided).
					DoAndReturn(func(_ context.Context, _ int64, text string, _ dto.Keyboard) error {
						assert.Contains(t, text, "Next")

						return nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "diff apply copies the proposed date/city over",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, MessageID: int(messageID), HasCallback: true, CallbackID: "cb-1",
				CallbackData: "competition:moderate:ajp:diff:70:apply",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().ApplyImportDiff(gomock.Any(), int64(70)).Return(true, nil)
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				sender.EXPECT().EditMessageWithKeyboard(gomock.Any(), chatID, int(messageID), "✅ Обновлено.", gomock.Any()).Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "diff apply twice is a silent no-op",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, HasCallback: true, CallbackID: "cb-1", CallbackData: "competition:moderate:ajp:diff:70:apply",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().ApplyImportDiff(gomock.Any(), int64(70)).Return(false, nil)
				sender.EXPECT().AnswerCallbackWithText(gomock.Any(), "cb-1", "Уже обработано.").Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "diff keep remembers the answer",
			u:    adminUser(),
			in: dto.Input{
				ChatID: chatID, MessageID: int(messageID), HasCallback: true, CallbackID: "cb-1",
				CallbackData: "competition:moderate:ajp:diff:70:keep",
			},
			prepare: func(sender *Mocksender, repo *Mockrepo, users *MockuserRepo) {
				repo.EXPECT().DismissImportDiff(gomock.Any(), int64(70)).Return(nil)
				sender.EXPECT().AnswerCallback(gomock.Any(), "cb-1").Return(nil)
				sender.EXPECT().
					EditMessageWithKeyboard(gomock.Any(), chatID, int(messageID), "Оставлено как есть.", gomock.Any()).
					Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)

			mockSender := NewMocksender(ctrl)
			mockRepo := NewMockrepo(ctrl)
			mockUsers := NewMockuserRepo(ctrl)

			tc.prepare(mockSender, mockRepo, mockUsers)

			uc := moderate.New(mockSender, mockRepo, mockUsers, adminTelegramID, slog.New(slog.DiscardHandler))

			err := uc.Handle(context.Background(), tc.u, tc.in)

			tc.expected(t, err)
		})
	}
}

func TestUseCase_Continue(t *testing.T) {
	t.Parallel()

	u := adminUser()
	draft := &model.CompetitionMergeDraft{UserID: 1, PendingCompetitionID: 55}

	tests := []struct {
		name     string
		in       dto.Input
		prepare  func(sender *Mocksender, repo *Mockrepo)
		expected func(t assert.TestingT, err error)
	}{
		{
			name:    "no message — no-op",
			in:      dto.Input{ChatID: chatID},
			prepare: func(sender *Mocksender, repo *Mockrepo) {},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "blank term is re-asked",
			in:   dto.Input{ChatID: chatID, HasMessage: true, Text: "   "},
			prepare: func(sender *Mocksender, repo *Mockrepo) {
				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, gomock.Any(), dto.Keyboard{
						dto.Row(dto.Button{Label: "❌ Отмена", Data: "competition:moderate:55:dup_cancel"}),
					}).
					Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "no results — draft stays active, admin can retry",
			in:   dto.Input{ChatID: chatID, HasMessage: true, Text: "nonexistent"},
			prepare: func(sender *Mocksender, repo *Mockrepo) {
				repo.EXPECT().SearchCompetitionsByTitle(gomock.Any(), "nonexistent", int64(55), 10).Return(nil, nil)
				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, gomock.Any(), dto.Keyboard{
						dto.Row(dto.Button{Label: "❌ Отмена", Data: "competition:moderate:55:dup_cancel"}),
					}).
					Return(nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "results shown as a picker",
			in:   dto.Input{ChatID: chatID, HasMessage: true, Text: "Moscow"},
			prepare: func(sender *Mocksender, repo *Mockrepo) {
				results := []*model.Competition{
					{ID: 60, Title: "Moscow Open", Date: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)},
				}
				repo.EXPECT().SearchCompetitionsByTitle(gomock.Any(), "Moscow", int64(55), 10).Return(results, nil)

				sender.EXPECT().
					SendWithKeyboard(gomock.Any(), chatID, "Это один из них?", gomock.Any()).
					DoAndReturn(func(_ context.Context, _ int64, _ string, kb dto.Keyboard) error {
						require.Len(t, kb, 2)
						assert.Equal(t, "competition:moderate:55:merge:60", kb[0][0].Data)
						assert.Equal(t, "competition:moderate:55:dup_cancel", kb[1][0].Data)

						return nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "failed to search",
			in:   dto.Input{ChatID: chatID, HasMessage: true, Text: "Moscow"},
			prepare: func(sender *Mocksender, repo *Mockrepo) {
				repo.EXPECT().SearchCompetitionsByTitle(gomock.Any(), "Moscow", int64(55), 10).Return(nil, errors.New("fail"))
			},
			expected: func(t assert.TestingT, err error) {
				assert.Error(t, err)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)

			mockSender := NewMocksender(ctrl)
			mockRepo := NewMockrepo(ctrl)
			mockUsers := NewMockuserRepo(ctrl)

			tc.prepare(mockSender, mockRepo)

			uc := moderate.New(mockSender, mockRepo, mockUsers, adminTelegramID, slog.New(slog.DiscardHandler))

			err := uc.Continue(context.Background(), u, draft, tc.in)

			tc.expected(t, err)
		})
	}
}
