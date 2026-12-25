package upload_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/ajp"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/upload"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

const (
	adminTelegramID int64 = 1001
	chatID          int64 = 777
	page                  = "<html></html>"
	maxPageBytes    int64 = 5 << 20
)

type mocks struct {
	sender   *Mocksender
	files    *Mockfiles
	importer *Mockimporter
	repo     *Mockrepo
	released *int
}

// locked lets the import have the lock.
func (m mocks) locked() {
	m.repo.EXPECT().TryImportLock(gomock.Any()).Return(func() { *m.released++ }, true, nil)
}

func (m mocks) downloaded() {
	m.files.EXPECT().Download(gomock.Any(), "f-1", maxPageBytes).Return([]byte(page), nil)
}

func competitions(n int) []*model.Competition {
	list := make([]*model.Competition, 0, n)
	for i := range n {
		list = append(list, &model.Competition{
			ID: int64(i + 1), Title: fmt.Sprintf("Open %d", i+1), Date: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
		})
	}

	return list
}

func TestUseCase_Handle(t *testing.T) {
	t.Parallel()

	admin := &model.User{ID: 1, TelegramID: adminTelegramID}

	file := func(name, mimeType string, size int64) dto.Input {
		return dto.Input{
			ChatID: chatID, HasMessage: true,
			Document: &dto.Document{FileID: "f-1", Name: name, MIMEType: mimeType, Size: size},
		}
	}

	htmlFile := file("events.html", "text/html", 1024)

	replies := func(m mocks, parts ...string) {
		m.sender.EXPECT().Send(gomock.Any(), chatID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ int64, text string) error {
				for _, p := range parts {
					assert.Contains(t, text, p)
				}

				return nil
			})
	}

	noErr := func(t *testing.T, err error) { assert.NoError(t, err) }

	tests := []struct {
		name     string
		u        *model.User
		in       dto.Input
		prepare  func(m mocks)
		expected func(t *testing.T, err error)
		released int
	}{
		{
			name:     "somebody else's file isn't an import",
			u:        &model.User{ID: 2, TelegramID: 2222},
			in:       htmlFile,
			prepare:  func(mocks) {},
			expected: func(t *testing.T, err error) { assert.ErrorIs(t, err, model.ErrSkip) },
		},
		{
			name:     "a message without a file",
			u:        admin,
			in:       dto.Input{ChatID: chatID, HasMessage: true, Text: "hi"},
			prepare:  func(mocks) {},
			expected: func(t *testing.T, err error) { assert.ErrorIs(t, err, model.ErrSkip) },
		},
		{
			name: "not an HTML file",
			u:    admin,
			in:   file("events.webarchive", "application/x-webarchive", 1024),
			prepare: func(m mocks) {
				replies(m, "Это не HTML-страница", ajp.SourceURL, "только HTML")
			},
			expected: noErr,
		},
		{
			name:     "too large by its claimed size — not even downloaded",
			u:        admin,
			in:       file("events.html", "text/html", maxPageBytes+1),
			prepare:  func(m mocks) { replies(m, "Файл слишком большой") },
			expected: noErr,
		},
		{
			name: "too large once downloaded",
			u:    admin,
			in:   file("EVENTS.HTM", "", 0),
			prepare: func(m mocks) {
				m.files.EXPECT().Download(gomock.Any(), "f-1", maxPageBytes).Return(nil, model.ErrFileTooLarge)
				replies(m, "Файл слишком большой")
			},
			expected: noErr,
		},
		{
			name: "download fails",
			u:    admin,
			in:   htmlFile,
			prepare: func(m mocks) {
				m.files.EXPECT().Download(gomock.Any(), "f-1", maxPageBytes).Return(nil, errors.New("fail"))
			},
			expected: func(t *testing.T, err error) { assert.Error(t, err) },
		},
		{
			name: "another import is running",
			u:    admin,
			in:   htmlFile,
			prepare: func(m mocks) {
				m.downloaded()
				m.repo.EXPECT().TryImportLock(gomock.Any()).Return(nil, false, nil)
				replies(m, "уже идёт другой импорт")
			},
			expected: noErr,
		},
		{
			name: "a page with nothing to import from",
			u:    admin,
			in:   htmlFile,
			prepare: func(m mocks) {
				m.downloaded()
				m.locked()
				m.importer.EXPECT().Import(gomock.Any(), page, false).
					Return(nil, &ajp.PageError{Reason: "причина", Err: errors.New("fail")})
				replies(m, "Импорт не получился: причина.", ajp.SourceURL)
			},
			expected: noErr,
			released: 1,
		},
		{
			name: "the import breaks off",
			u:    admin,
			in:   htmlFile,
			prepare: func(m mocks) {
				m.downloaded()
				m.locked()
				m.importer.EXPECT().Import(gomock.Any(), page, false).Return(nil, errors.New("fail"))
			},
			expected: func(t *testing.T, err error) { assert.Error(t, err) },
			released: 1,
		},
		{
			name: "nothing new and nothing pending is still answered",
			u:    admin,
			in:   file("page", "text/html", 1024),
			prepare: func(m mocks) {
				m.downloaded()
				m.locked()
				m.importer.EXPECT().Import(gomock.Any(), page, false).Return(&ajp.Report{TotalCards: 54, Matched: 7}, nil)
				m.repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return(nil, nil)
				m.sender.EXPECT().Send(
					gomock.Any(), chatID,
					"Импорт AJP: page\n\nКарточек на странице: 54, подходят: 7\nНичего нового нет",
				).Return(nil)
				m.importer.EXPECT().NotifyDiffs(gomock.Any(), gomock.Len(0)).Return(nil)
			},
			expected: noErr,
			released: 1,
		},
		{
			name: "nothing new, but an earlier import is still waiting for a decision",
			u:    admin,
			in:   htmlFile,
			prepare: func(m mocks) {
				m.downloaded()
				m.locked()
				m.importer.EXPECT().Import(gomock.Any(), page, false).Return(&ajp.Report{TotalCards: 54, Matched: 7}, nil)
				m.repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return(competitions(3), nil)
				m.sender.EXPECT().SendWithKeyboard(
					gomock.Any(), chatID,
					"Импорт AJP: events.html\n\nКарточек на странице: 54, подходят: 7\nНичего нового нет\n\n"+
						"Ждут решения: 3 (вместе с прошлыми импортами)",
					ajp.PendingKeyboard(),
				).Return(nil)
				m.importer.EXPECT().NotifyDiffs(gomock.Any(), gomock.Len(0)).Return(nil)
			},
			expected: noErr,
			released: 1,
		},
		{
			name: "the whole outcome: summary first, then a question per change",
			u:    admin,
			in:   htmlFile,
			prepare: func(m mocks) {
				diffs := []ajp.DiffNotice{{ProposedCity: "Казань"}}

				m.downloaded()
				m.locked()
				m.importer.EXPECT().Import(gomock.Any(), page, false).Return(&ajp.Report{
					TotalCards: 54, Matched: 7, Created: competitions(1), Diffs: diffs,
					Skipped:            []ajp.SkippedCard{{Name: "Odd Open", Reason: "дата не получается разобрать"}},
					UntranslatedCities: []string{"Nowhereville", "Elsewhere"},
				}, nil)
				m.repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return(competitions(1), nil)

				summary := m.sender.EXPECT().SendWithKeyboard(
					gomock.Any(), chatID,
					"Импорт AJP: events.html\n\nКарточек на странице: 54, подходят: 7\n"+
						"Новых: 1, изменились: 1, пропущено: 1\n\n"+
						"Новые:\n• Open 1 — 20 ноября 2026\n\n"+
						"Пропущены:\n• Odd Open — дата не получается разобрать\n\n"+
						"Города без перевода: Nowhereville, Elsewhere\n\n"+
						"Ждут решения: 1",
					ajp.PendingKeyboard(),
				).Return(nil)
				m.importer.EXPECT().NotifyDiffs(gomock.Any(), diffs).After(summary).Return(nil)
			},
			expected: noErr,
			released: 1,
		},
		{
			name: "however much there is, it fits into one message",
			u:    admin,
			in:   htmlFile,
			prepare: func(m mocks) {
				created := competitions(200)
				for _, c := range created {
					c.Title = strings.Repeat("🥋", 100)
				}

				skipped := make([]ajp.SkippedCard, 200)
				for i := range skipped {
					skipped[i] = ajp.SkippedCard{Name: strings.Repeat("я", 100), Reason: "причина"}
				}

				m.downloaded()
				m.locked()
				m.importer.EXPECT().Import(gomock.Any(), page, false).
					Return(&ajp.Report{TotalCards: 400, Matched: 400, Created: created, Skipped: skipped}, nil)
				m.repo.EXPECT().ListPendingUnauthored(gomock.Any()).Return(created, nil)
				m.sender.EXPECT().SendWithKeyboard(gomock.Any(), chatID, gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, _ int64, text string, _ dto.Keyboard) error {
						assert.LessOrEqual(t, len(utf16.Encode([]rune(text))), 4096)
						assert.True(t, strings.HasSuffix(text, "Ждут решения: 200"))

						return nil
					})
				m.importer.EXPECT().NotifyDiffs(gomock.Any(), gomock.Any()).Return(nil)
			},
			expected: noErr,
			released: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			m := mocks{
				sender: NewMocksender(ctrl), files: NewMockfiles(ctrl), importer: NewMockimporter(ctrl),
				repo: NewMockrepo(ctrl), released: new(int),
			}

			tc.prepare(m)

			err := upload.New(m.sender, m.files, m.importer, m.repo, adminTelegramID).Handle(context.Background(), tc.u, tc.in)

			tc.expected(t, err)
			require.Equal(t, tc.released, *m.released, "the lock must be given back exactly when it was taken")
		})
	}
}
