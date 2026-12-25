package ajp_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/ajp"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

const adminChatID int64 = 1001

var fixedToday = time.Date(2026, time.January, 15, 0, 0, 0, 0, time.UTC)

func card(id int64, name, date, url, country, muted string) string {
	return fmt.Sprintf(
		`<div class="event-bg cover-bg eventItem" data-id="%d" data-name="%s" data-date="%s" data-url="%s" data-country="%s">
			<p class="muted">%s</p>
		</div>`,
		id, name, date, url, country, muted,
	)
}

func pageHTML(cards ...string) string {
	return `<html><body><section id="upcoming-events">` + strings.Join(cards, "") + `</section></body></html>`
}

func newUseCase(
	bot *Mocksender, r *Mockrepo, pages *MockpageLoader, countries []string, cityDict map[string]string,
) *ajp.UseCase {
	return ajp.NewWithClock(bot, r, pages, adminChatID, countries, cityDict, func() time.Time { return fixedToday })
}

func TestRun_monitoringFailures(t *testing.T) {
	t.Parallel()

	t.Run("page request itself fails", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		pages.EXPECT().Load(gomock.Any()).Return("", 0, errors.New("dial timeout"))
		bot.EXPECT().Send(gomock.Any(), adminChatID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ int64, text string) error {
				assert.Contains(t, text, "Импорт AJP не работает")

				return nil
			})

		uc := newUseCase(bot, repo, pages, []string{"RU"}, nil)

		_, err := uc.Run(context.Background(), false)
		assert.Error(t, err)
	})

	t.Run("non-200 status", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		pages.EXPECT().Load(gomock.Any()).Return("", 503, nil)
		bot.EXPECT().Send(gomock.Any(), adminChatID, gomock.Any()).Return(nil)

		uc := newUseCase(bot, repo, pages, []string{"RU"}, nil)

		_, err := uc.Run(context.Background(), false)
		assert.Error(t, err)
	})

	t.Run("not a single eventItem card", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		pages.EXPECT().Load(gomock.Any()).Return(`<html><body><section id="upcoming-events"></section></body></html>`, 200, nil)
		bot.EXPECT().Send(gomock.Any(), adminChatID, gomock.Any()).Return(nil)

		uc := newUseCase(bot, repo, pages, []string{"RU"}, nil)

		_, err := uc.Run(context.Background(), false)
		assert.Error(t, err)
	})

	t.Run("a card missing a required attribute", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(`<div class="event-bg cover-bg eventItem" data-id="1" data-date="October 10"></div>`)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)
		bot.EXPECT().Send(gomock.Any(), adminChatID, gomock.Any()).Return(nil)

		uc := newUseCase(bot, repo, pages, []string{"RU"}, nil)

		_, err := uc.Run(context.Background(), false)
		assert.Error(t, err)
	})
}

func TestRun_countryFilter(t *testing.T) {
	t.Parallel()

	t.Run("empty AJP_COUNTRIES reports but creates nothing", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1", "RU", "Luzhniki, Moscow, Russia"),
			card(2, "Minsk Open", "October 11", "https://ajptour.com/en/event/2", "BY", "Arena, Minsk, Belarus"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)
		// No repo/bot calls at all: nothing matches an empty filter, and
		// nothing is created or sent either way.

		uc := newUseCase(bot, repo, pages, []string{}, nil)

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Equal(t, 2, report.TotalCards)
		assert.Equal(t, map[string]int{"RU": 1, "BY": 1}, report.CountryCounts)
		assert.Empty(t, report.Created)
	})

	t.Run("a country can be narrowed down to some of its cities", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Abu Dhabi Open", "October 10", "https://ajptour.com/en/event/1", "AE", "Mubadala Arena, Abu Dhabi, UAE"),
			card(2, "Dubai Open", "October 11", "https://ajptour.com/en/event/2", "AE", "Venue, DUBAI, UAE"),
			card(3, "Al Ain Open", "October 12", "https://ajptour.com/en/event/3", "AE", "Venue, Al Ain, UAE"),
			card(4, "Mystery Open", "October 13", "https://ajptour.com/en/event/4", "AE", "UAE"),
			card(5, "Dubai in Turkey", "October 14", "https://ajptour.com/en/event/5", "TR", "Venue, Dubai, Turkey"),
			card(6, "Kazan Open", "October 15", "https://ajptour.com/en/event/6", "RU", "Venue, Kazan, Russia"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)
		repo.EXPECT().FindSourceByURL(gomock.Any(), gomock.Any()).Return(nil, model.ErrNotFound).Times(3)

		uc := newUseCase(bot, repo, pages, []string{"RU", "AE:Dubai", "ae: Abu Dhabi", "TR:Istanbul"}, nil)

		report, err := uc.Run(context.Background(), true)
		require.NoError(t, err)

		var created []string
		for _, c := range report.Created {
			created = append(created, c.Title)
		}

		assert.Equal(t, []string{"Abu Dhabi Open", "Dubai Open", "Kazan Open"}, created)
		require.Len(t, report.Skipped, 1, "no city to tell by, so the admin has to look")
		assert.Equal(t, "Mystery Open", report.Skipped[0].Name)
		assert.Equal(t, 4, report.Matched)
	})

	t.Run("a card outside AJP_COUNTRIES is ignored, not reported", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Paris Open", "October 10", "https://ajptour.com/en/event/1", "FR", "Venue, Paris, France"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)
		// No FindSourceByURL, no creates, no sends — FR never matches RU.

		uc := newUseCase(bot, repo, pages, []string{"RU"}, nil)

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Empty(t, report.Created)
		assert.Empty(t, report.Skipped)
	})
}

func TestRun_createsNewCompetitions(t *testing.T) {
	t.Parallel()

	t.Run("a single one comes with its own moderation buttons", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1", "RU", "Luzhniki, Moscow, Russia"),
			card(2, "Paris Open", "October 10", "https://ajptour.com/en/event/2", "FR", "Venue, Paris, France"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)
		repo.EXPECT().FindSourceByURL(gomock.Any(), "https://ajptour.com/en/event/1").Return(nil, model.ErrNotFound)

		repo.EXPECT().
			CreateImportedCompetition(
				gomock.Any(), "Moscow Open", gomock.Any(), gomock.Nil(), gomock.Any(), "https://ajptour.com/en/event/1",
			).
			DoAndReturn(
				func(
					_ context.Context, title string, date time.Time, _ *time.Time, city *string, _ string,
				) (*model.Competition, error) {
					require.NotNil(t, city)
					assert.Equal(t, "Москва", *city)
					assert.Equal(t, time.Date(2026, time.October, 10, 0, 0, 0, 0, time.UTC), date)

					return &model.Competition{ID: 7, Title: title, Date: date, City: city}, nil
				},
			)

		bot.EXPECT().
			SendWithKeyboard(gomock.Any(), adminChatID, gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, _ int64, text string, kb dto.Keyboard) error {
				assert.Contains(t, text, "AJP: новое соревнование на проверке")
				assert.Contains(t, text, "Moscow Open")
				assert.Equal(t, "competition:moderate:7:approve", kb[0][0].Data)
				assert.Equal(t, "competition:moderate:7:reject", kb[0][1].Data)
				assert.Equal(t, "competition:moderate:7:dup", kb[1][0].Data)

				return nil
			})

		uc := newUseCase(bot, repo, pages, []string{"RU"}, map[string]string{"Moscow": "Москва"})

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		require.Len(t, report.Created, 1)
		assert.Equal(t, 2, report.TotalCards)
		assert.Equal(t, 1, report.Matched)
	})

	t.Run("several come as one list to decide on together or one by one", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		var cards []string

		for i := int64(1); i <= 32; i++ {
			cards = append(cards, card(
				i, fmt.Sprintf("Open %d", i), "October 10", fmt.Sprintf("https://ajptour.com/en/event/%d", i), "RU",
				"Venue, Moscow, Russia",
			))
		}

		pages.EXPECT().Load(gomock.Any()).Return(pageHTML(cards...), 200, nil)
		repo.EXPECT().FindSourceByURL(gomock.Any(), gomock.Any()).Return(nil, model.ErrNotFound).Times(32)
		repo.EXPECT().
			CreateImportedCompetition(
				gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
			).
			DoAndReturn(
				func(
					_ context.Context, title string, date time.Time, _ *time.Time, city *string, _ string,
				) (*model.Competition, error) {
					return &model.Competition{ID: 7, Title: title, Date: date, City: city}, nil
				},
			).
			Times(32)

		bot.EXPECT().
			SendWithKeyboard(gomock.Any(), adminChatID, gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, _ int64, text string, kb dto.Keyboard) error {
				assert.Contains(t, text, "AJP: новых соревнований на проверке — 32")
				assert.Contains(t, text, "• Open 30 — ")
				assert.NotContains(t, text, "Open 31")
				assert.Contains(t, text, "…и ещё 2")
				assert.Equal(t, ajp.PendingKeyboard(), kb)

				return nil
			})

		uc := newUseCase(bot, repo, pages, []string{"RU"}, nil)

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Len(t, report.Created, 32)
	})

	t.Run("a link somebody has submitted meanwhile isn't new", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1", "RU", "Venue, Moscow, Russia"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)
		repo.EXPECT().FindSourceByURL(gomock.Any(), gomock.Any()).Return(nil, model.ErrNotFound)
		repo.EXPECT().
			CreateImportedCompetition(
				gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
			).
			Return(nil, model.ErrDuplicateSource)

		uc := newUseCase(bot, repo, pages, []string{"RU"}, nil)

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Empty(t, report.Created)
	})
}

func TestPendingKeyboard(t *testing.T) {
	t.Parallel()

	assert.Equal(t, dto.Keyboard{
		dto.Row(dto.Button{Label: "✅ Одобрить все", Data: "competition:moderate:ajp:approve_all"}),
		dto.Row(dto.Button{Label: "👀 Смотреть по одному", Data: "competition:moderate:ajp:review:0"}),
	}, ajp.PendingKeyboard())
}

func TestRun_urlWithUTMParamsStillDedupes(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

	html := pageHTML(
		card(
			1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1?utm_source=newsletter&utm_campaign=x",
			"RU", "Venue, Moscow, Russia",
		),
	)
	pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)

	// The stored source is already the stripped, canonical form — proving
	// the lookup key is the normalized URL, not AJP's own raw one.
	repo.EXPECT().FindSourceByURL(gomock.Any(), "https://ajptour.com/en/event/1").
		DoAndReturn(func(_ context.Context, url string) (*model.CompetitionSource, error) {
			assert.NotContains(t, url, "utm_")

			return &model.CompetitionSource{CompetitionID: 50, URL: url, IsPrimary: true}, nil
		})

	city := "Москва"
	repo.EXPECT().GetCompetition(gomock.Any(), int64(50)).
		Return(&model.Competition{
			ID: 50, Title: "Moscow Open", Date: time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC), City: &city,
		}, nil)

	// No CreateImportedCompetition at all: a UTM-decorated URL must never
	// be treated as a brand new one.

	uc := newUseCase(bot, repo, pages, []string{"RU"}, map[string]string{"Moscow": "Москва"})

	report, err := uc.Run(context.Background(), false)
	require.NoError(t, err)
	assert.Empty(t, report.Created)
	assert.Empty(t, report.Diffs)
}

func TestRun_multiDayEventGetsAnEndDate(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

	html := pageHTML(
		card(1, "Moscow Open", "October 10 - 11", "https://ajptour.com/en/event/1", "RU", "Venue, Moscow, Russia"),
	)
	pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)
	repo.EXPECT().FindSourceByURL(gomock.Any(), gomock.Any()).Return(nil, model.ErrNotFound)

	repo.EXPECT().
		CreateImportedCompetition(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(
			func(
				_ context.Context, title string, date time.Time, endDate *time.Time, city *string, _ string,
			) (*model.Competition, error) {
				require.NotNil(t, endDate)
				assert.Equal(t, date.AddDate(0, 0, 1), *endDate)

				return &model.Competition{ID: 7, Title: title, Date: date, EndDate: endDate, City: city}, nil
			},
		)
	bot.EXPECT().SendWithKeyboard(gomock.Any(), adminChatID, gomock.Any(), gomock.Any()).Return(nil)

	uc := newUseCase(bot, repo, pages, []string{"RU"}, map[string]string{"Moscow": "Москва"})

	_, err := uc.Run(context.Background(), false)
	require.NoError(t, err)
}

func TestRun_existingCompetitions(t *testing.T) {
	t.Parallel()

	t.Run("unchanged — no diff, no message", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1", "RU", "Venue, Moscow, Russia"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)

		repo.EXPECT().FindSourceByURL(gomock.Any(), "https://ajptour.com/en/event/1").
			Return(&model.CompetitionSource{CompetitionID: 50, URL: "https://ajptour.com/en/event/1", IsPrimary: true}, nil)

		city := "Москва"
		repo.EXPECT().GetCompetition(gomock.Any(), int64(50)).
			Return(&model.Competition{ID: 50, Title: "Moscow Open", Date: time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC), City: &city}, nil)

		// No CreateImportDiff, no bot calls — nothing drifted.

		uc := newUseCase(bot, repo, pages, []string{"RU"}, map[string]string{"Moscow": "Москва"})

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Empty(t, report.Diffs)
	})

	t.Run("city drifted — diff recorded and admin notified, record itself untouched", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1", "RU", "Venue, Saint Petersburg, Russia"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)

		repo.EXPECT().FindSourceByURL(gomock.Any(), "https://ajptour.com/en/event/1").
			Return(&model.CompetitionSource{CompetitionID: 50, URL: "https://ajptour.com/en/event/1", IsPrimary: true}, nil)

		// The admin once kept the date as it was; this is another proposal.
		dismissedAt := time.Now()
		repo.EXPECT().GetImportDiff(gomock.Any(), int64(50)).
			Return(&model.CompetitionImportDiff{
				CompetitionID: 50, ProposedDate: time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC), DismissedAt: &dismissedAt,
			}, nil)

		oldCity := "Москва"
		repo.EXPECT().GetCompetition(gomock.Any(), int64(50)).
			Return(&model.Competition{
				ID: 50, Title: "Moscow Open", Date: time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC), City: &oldCity,
			}, nil)

		repo.EXPECT().
			CreateImportDiff(gomock.Any(), int64(50), gomock.Any(), gomock.Nil(), gomock.Any()).
			DoAndReturn(func(_ context.Context, _ int64, _ time.Time, _ *time.Time, city *string) error {
				require.NotNil(t, city)
				assert.Equal(t, "Санкт-Петербург", *city)

				return nil
			})

		bot.EXPECT().
			SendWithKeyboard(gomock.Any(), adminChatID, gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, _ int64, text string, kb dto.Keyboard) error {
				assert.Contains(t, text, "расхождение")
				assert.Contains(t, text, "Москва")
				assert.Contains(t, text, "Санкт-Петербург")
				assert.Equal(t, "competition:moderate:ajp:diff:50:apply", kb[0][0].Data)
				assert.Equal(t, "competition:moderate:ajp:diff:50:keep", kb[0][1].Data)

				return nil
			})

		uc := newUseCase(bot, repo, pages, []string{"RU"}, map[string]string{"Saint Petersburg": "Санкт-Петербург"})

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		require.Len(t, report.Diffs, 1)
	})

	t.Run("a proposal the admin already declined isn't sent again", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1", "RU", "Venue, Saint Petersburg, Russia"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)

		repo.EXPECT().FindSourceByURL(gomock.Any(), "https://ajptour.com/en/event/1").
			Return(&model.CompetitionSource{CompetitionID: 50, URL: "https://ajptour.com/en/event/1", IsPrimary: true}, nil)

		date := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
		oldCity, newCity, dismissedAt := "Москва", "Санкт-Петербург", time.Now()

		repo.EXPECT().GetCompetition(gomock.Any(), int64(50)).
			Return(&model.Competition{ID: 50, Title: "Moscow Open", Date: date, City: &oldCity}, nil)
		repo.EXPECT().GetImportDiff(gomock.Any(), int64(50)).
			Return(&model.CompetitionImportDiff{
				CompetitionID: 50, ProposedDate: date, ProposedCity: &newCity, DismissedAt: &dismissedAt,
			}, nil)

		uc := newUseCase(bot, repo, pages, []string{"RU"}, map[string]string{"Saint Petersburg": "Санкт-Петербург"})

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Empty(t, report.Diffs)
	})

	t.Run("a rejected competition is left alone however much it drifts", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1", "RU", "Venue, Moscow, Russia"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)

		repo.EXPECT().FindSourceByURL(gomock.Any(), "https://ajptour.com/en/event/1").
			Return(&model.CompetitionSource{CompetitionID: 50, URL: "https://ajptour.com/en/event/1", IsPrimary: true}, nil)
		repo.EXPECT().GetCompetition(gomock.Any(), int64(50)).
			Return(&model.Competition{
				ID: 50, Title: "Moscow Open", Status: model.CompetitionStatusRejected,
				Date: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
			}, nil)

		uc := newUseCase(bot, repo, pages, []string{"RU"}, map[string]string{"Moscow": "Москва"})

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Empty(t, report.Created)
		assert.Empty(t, report.Diffs)
	})
}

func TestRun_skippedCards(t *testing.T) {
	t.Parallel()

	t.Run("unparseable city is skipped and reported, not created", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1", "RU", "SomewhereUnstructured"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)

		uc := newUseCase(bot, repo, pages, []string{"RU"}, nil)

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Empty(t, report.Created)
		require.Len(t, report.Skipped, 1)
		assert.Equal(t, "Moscow Open", report.Skipped[0].Name)
	})

	t.Run("unrecognized date is skipped and reported", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Moscow Open", "sometime soon", "https://ajptour.com/en/event/1", "RU", "Venue, Moscow, Russia"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)

		uc := newUseCase(bot, repo, pages, []string{"RU"}, nil)

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Empty(t, report.Created)
		require.Len(t, report.Skipped, 1)
	})

	t.Run("untranslated city is still imported, just flagged", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

		html := pageHTML(
			card(1, "Somewhere Open", "October 10", "https://ajptour.com/en/event/1", "RU", "Venue, Nowhereville, Russia"),
		)
		pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)

		repo.EXPECT().FindSourceByURL(gomock.Any(), gomock.Any()).Return(nil, model.ErrNotFound)
		repo.EXPECT().
			CreateImportedCompetition(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(
				func(_ context.Context, title string, date time.Time, _ *time.Time, city *string, _ string) (*model.Competition, error) {
					require.NotNil(t, city)
					assert.Equal(t, "Nowhereville", *city) // kept as-is, no dictionary entry

					return &model.Competition{ID: 7, Title: title, Date: date, City: city}, nil
				},
			)
		bot.EXPECT().SendWithKeyboard(gomock.Any(), adminChatID, gomock.Any(), gomock.Any()).Return(nil)

		uc := newUseCase(bot, repo, pages, []string{"RU"}, map[string]string{})

		report, err := uc.Run(context.Background(), false)
		require.NoError(t, err)
		assert.Equal(t, []string{"Nowhereville"}, report.UntranslatedCities)
	})
}

func TestRun_dryRun(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	bot, repo, pages := NewMocksender(ctrl), NewMockrepo(ctrl), NewMockpageLoader(ctrl)

	html := pageHTML(
		card(1, "Moscow Open", "October 10", "https://ajptour.com/en/event/1", "RU", "Venue, Moscow, Russia"),
	)
	pages.EXPECT().Load(gomock.Any()).Return(html, 200, nil)
	repo.EXPECT().FindSourceByURL(gomock.Any(), gomock.Any()).Return(nil, model.ErrNotFound)
	// Deliberately no CreateImportedCompetition/bot expectations at
	// all: dry-run must not call any of them.

	uc := newUseCase(bot, repo, pages, []string{"RU"}, map[string]string{"Moscow": "Москва"})

	report, err := uc.Run(context.Background(), true)
	require.NoError(t, err)
	require.Len(t, report.Created, 1)
	assert.Equal(t, "Moscow Open", report.Created[0].Title)
	assert.Equal(t, int64(0), report.Created[0].ID)
}
