// Package ajp turns AJP's own federation events page into pending catalog
// entries nobody has to type in by hand, and leaves anything uncertain for
// the admin to decide via competition/moderate (see that package's own
// "ajp:..." callbacks). Importer does that for a page somebody already has
// (see import/upload); UseCase also gets the page itself and reports a
// failure to — that's one run of cmd/cron/competition_import/ajp.
//
// It never fetches a single event's own page (/en/event/{id}) — that's
// bot-protected on the live site and explicitly off-limits — everything
// it needs rides the one list page's own data-* attributes and the city
// line next to each card.
package ajp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/ajp/parse"
	"github.com/khambek-archakov/jitLog/internal/usecase/internal/urlnorm"
)

// SourceURL is the one page this importer is ever allowed to read — never
// configurable, so a bad env var can't quietly point it somewhere else.
const SourceURL = "https://ajptour.com/en/federation/1/events"

// userAgent identifies this bot honestly rather than pretending to be a
// browser — the site's own robots.txt allows this path for User-agent: *.
const userAgent = "JitLogBot (+https://t.me/JitLogBot)"

// Report summarizes exactly one import — what it found, what it did (or
// would have done, under --dry-run), and anything that needs a human's
// attention. Nothing here depends on whether the run actually wrote to
// the database, so the same type and the same FormatReport serve both a
// real run's log line and --dry-run's own stdout printout.
type Report struct {
	TotalCards    int
	CountryCounts map[string]int

	// Matched is how many of those cards are from the places being
	// imported at all.
	Matched int

	// Created holds, for a real run, the row exactly as the database
	// returned it; for --dry-run, a Competition built in memory purely
	// for display (its ID is always zero — nothing was inserted).
	Created []*model.Competition
	Diffs   []DiffNotice
	Skipped []SkippedCard

	// UntranslatedCities lists, once each, every English city name this
	// run saw that configs/ajp_cities.txt has no entry for — the city
	// itself was still imported as-is, this is purely a nudge to extend
	// the dictionary.
	UntranslatedCities []string
}

// DiffNotice is one existing competition whose date or city the source
// now disagrees with — never applied automatically, only ever proposed
// (see model.CompetitionImportDiff).
type DiffNotice struct {
	Competition     *model.Competition
	ProposedDate    time.Time
	ProposedEndDate *time.Time
	ProposedCity    string
}

// SkippedCard is one eventItem card this run chose not to import at all —
// an unparseable date, a date too far ahead, or a city it couldn't make
// sense of. A card outside AJP_COUNTRIES is never recorded here at all;
// decision 5 (see the main project memory) is explicit that those are
// ignored silently, not reported.
type SkippedCard struct {
	Name   string
	Reason string
}

// PageError means there is nothing to import from the page at all: it's
// some other page, or its layout has changed. Err is one of parse's own
// errors, Reason says the same for a person.
type PageError struct {
	Reason string
	Err    error
}

func (e *PageError) Error() string { return fmt.Sprintf("unusable page: %v", e.Err) }

func (e *PageError) Unwrap() error { return e.Err }

// Importer imports one already obtained page.
type Importer struct {
	bot         sender
	repo        repo
	adminChatID int64
	// places maps a country code to its wanted cities, all in upper case.
	// An empty string among them means the whole country.
	places      map[string][]string
	cityDict    map[string]string
	now         func() time.Time
	sourceLabel string
}

// NewImporter builds an Importer. countries is AJP_COUNTRIES already split
// on comma, each entry a country code or "country:city" — an empty slice means "report only, import nothing"
// (decision 5), which is different from the caller choosing its own default
// list when the env var was unset entirely; whatever it's handed is exactly
// what's enforced.
func NewImporter(bot sender, r repo, adminChatID int64, countries []string, cityDict map[string]string) *Importer {
	places := make(map[string][]string)

	for _, c := range countries {
		country, city, _ := strings.Cut(strings.ToUpper(c), ":")
		country = strings.TrimSpace(country)
		places[country] = append(places[country], strings.TrimSpace(city))
	}

	return &Importer{bot: bot, repo: r, adminChatID: adminChatID, places: places, cityDict: cityDict, now: time.Now}
}

// UseCase is Importer plus where the page comes from.
type UseCase struct {
	*Importer

	pages pageLoader
}

// New builds a UseCase — see NewImporter for countries.
func New(bot sender, r repo, pages pageLoader, adminChatID int64, countries []string, cityDict map[string]string) *UseCase {
	return &UseCase{Importer: NewImporter(bot, r, adminChatID, countries, cityDict), pages: pages}
}

// NewWithClock is New with an overridable clock — exported only so tests
// can pin "today" deterministically; every real caller just uses New.
func NewWithClock(
	bot sender, r repo, pages pageLoader, adminChatID int64, countries []string, cityDict map[string]string,
	now func() time.Time,
) *UseCase {
	uc := New(bot, r, pages, adminChatID, countries, cityDict)
	uc.now = now

	return uc
}

// SetSourceLabel adds a one-line "Источник: ..." note under the new-
// competitions notification — cmd/cron/competition_import/ajp sets this to
// the file's own name when run with --from-file, so it's obvious the data
// didn't come from the live site. Left empty (the default), nothing is
// added.
func (im *Importer) SetSourceLabel(label string) {
	im.sourceLabel = label
}

// Run gets the page, imports it and tells the admin the outcome. dryRun
// skips every database write and every Telegram send except the one
// monitoring-failure message (there is nothing to preview if the page
// itself never came back) — everything it would otherwise have done instead
// fills the returned Report.
func (uc *UseCase) Run(ctx context.Context, dryRun bool) (*Report, error) {
	body, status, err := uc.pages.Load(ctx)
	if err != nil {
		return nil, uc.monitoringFailure(ctx, fmt.Sprintf("страница недоступна: %v", err))
	}

	if status != 200 {
		return nil, uc.monitoringFailure(ctx, fmt.Sprintf("у страницы статус %d", status))
	}

	report, err := uc.Import(ctx, body, dryRun)

	var pageErr *PageError
	if errors.As(err, &pageErr) {
		return nil, uc.monitoringFailure(ctx, pageErr.Reason)
	}
	if err != nil {
		return nil, err
	}

	if dryRun {
		return report, nil
	}

	if err := uc.notifyNew(ctx, report.Created); err != nil {
		return nil, err
	}

	if err := uc.NotifyDiffs(ctx, report.Diffs); err != nil {
		return nil, err
	}

	return report, nil
}

// Import saves whatever is new on the page and records what has changed,
// without telling anybody — that's up to the caller. dryRun only fills the
// Report and writes nothing. A page with nothing to import from at all is a
// *PageError.
func (im *Importer) Import(ctx context.Context, page string, dryRun bool) (*Report, error) {
	events, err := parse.ParseEvents(page)
	if err != nil {
		return nil, &PageError{Reason: pageErrorReason(err), Err: err}
	}

	today := startOfDayUTC(im.now())
	report := &Report{TotalCards: len(events), CountryCounts: countByCountry(events)}
	seenUntranslated := make(map[string]bool)

	for _, event := range events {
		if !im.wants(event) {
			continue
		}

		report.Matched++

		if err := im.processEvent(ctx, event, today, dryRun, report, seenUntranslated); err != nil {
			return nil, err
		}
	}

	return report, nil
}

// wants reports whether event takes place somewhere being imported.
func (im *Importer) wants(event parse.Event) bool {
	cities, ok := im.places[strings.ToUpper(event.CountryCode)]
	if !ok {
		return false
	}

	// With no city to go by, it might be one of the wanted ones: let it
	// through, so it's reported as skipped rather than lost silently.
	if event.City == nil || slices.Contains(cities, "") {
		return true
	}

	return slices.Contains(cities, strings.ToUpper(*event.City))
}

func pageErrorReason(err error) string {
	switch {
	case errors.Is(err, parse.ErrNoEvents):
		return "на странице нет ни одной карточки соревнования"
	case errors.Is(err, parse.ErrMissingAttributes):
		return "у карточек на странице не хватает нужных полей — похоже, вёрстка страницы изменилась"
	default:
		return fmt.Sprintf("страница не разбирается: %v", err)
	}
}

func (im *Importer) processEvent(
	ctx context.Context, event parse.Event, today time.Time, dryRun bool, report *Report, seenUntranslated map[string]bool,
) error {
	if event.City == nil {
		report.Skipped = append(report.Skipped, SkippedCard{Name: event.Name, Reason: "город не получается определить"})
		return nil
	}

	date, endDate, err := parse.ResolveDate(event.DateRaw, today)
	if err != nil {
		report.Skipped = append(report.Skipped, SkippedCard{Name: event.Name, Reason: dateSkipReason(event.DateRaw, err)})
		return nil
	}

	normalizedURL, ok := urlnorm.Normalize(event.URL)
	if !ok {
		report.Skipped = append(report.Skipped, SkippedCard{Name: event.Name, Reason: "ссылка не получается разобрать"})
		return nil
	}

	russianCity, translated := translateCity(im.cityDict, *event.City)
	if !translated && !seenUntranslated[*event.City] {
		seenUntranslated[*event.City] = true
		report.UntranslatedCities = append(report.UntranslatedCities, *event.City)
	}

	var endDatePtr *time.Time
	if !endDate.Equal(date) {
		endDatePtr = &endDate
	}

	source, err := im.repo.FindSourceByURL(ctx, normalizedURL)

	switch {
	case errors.Is(err, model.ErrNotFound):
		return im.handleNew(ctx, event.Name, date, endDatePtr, russianCity, normalizedURL, dryRun, report)

	case err == nil:
		return im.handleExisting(ctx, source.CompetitionID, date, endDatePtr, russianCity, dryRun, report)

	default:
		return fmt.Errorf("find competition source by url: %w", err)
	}
}

func (im *Importer) handleNew(
	ctx context.Context, title string, date time.Time, endDate *time.Time, city, url string, dryRun bool,
	report *Report,
) error {
	if dryRun {
		report.Created = append(report.Created, &model.Competition{Title: title, Date: date, EndDate: endDate, City: &city})
		return nil
	}

	created, err := im.repo.CreateImportedCompetition(ctx, title, date, endDate, &city, url)
	if errors.Is(err, model.ErrDuplicateSource) {
		return nil // a user submitted this very link a moment ago.
	}
	if err != nil {
		return fmt.Errorf("create imported competition: %w", err)
	}

	report.Created = append(report.Created, created)

	return nil
}

func (im *Importer) handleExisting(
	ctx context.Context, competitionID int64, date time.Time, endDate *time.Time, city string, dryRun bool, report *Report,
) error {
	existing, err := im.repo.GetCompetition(ctx, competitionID)
	if err != nil {
		return fmt.Errorf("get competition: %w", err)
	}

	if existing.Status == model.CompetitionStatusRejected {
		return nil // not in the catalog, so nothing there to keep up to date.
	}

	if !competitionDrifted(existing, date, endDate, city) {
		return nil
	}

	dismissed, err := im.alreadyDismissed(ctx, existing.ID, date, endDate, city)
	if err != nil {
		return err
	}

	if dismissed {
		return nil
	}

	if !dryRun {
		if err := im.repo.CreateImportDiff(ctx, existing.ID, date, endDate, &city); err != nil {
			return fmt.Errorf("create competition import diff: %w", err)
		}
	}

	report.Diffs = append(
		report.Diffs, DiffNotice{Competition: existing, ProposedDate: date, ProposedEndDate: endDate, ProposedCity: city},
	)

	return nil
}

// alreadyDismissed reports whether the admin has already answered
// "➡️ Оставить" to this exact proposal. A different one (the source moved
// the date again) is a new question.
func (im *Importer) alreadyDismissed(
	ctx context.Context, competitionID int64, date time.Time, endDate *time.Time, city string,
) (bool, error) {
	diff, err := im.repo.GetImportDiff(ctx, competitionID)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get competition import diff: %w", err)
	}

	same := diff.ProposedDate.Equal(date) &&
		datePtrEqual(diff.ProposedEndDate, endDate) &&
		diff.ProposedCity != nil && *diff.ProposedCity == city

	return diff.DismissedAt != nil && same, nil
}

func (uc *UseCase) monitoringFailure(ctx context.Context, reason string) error {
	if err := uc.bot.Send(ctx, uc.adminChatID, "Импорт AJP не работает: "+reason); err != nil {
		return err
	}

	return fmt.Errorf("ajp import: %s", reason)
}

// dateSkipReason turns a parse.ResolveDate failure into a plain-language
// reason for Report.Skipped — the sentinel errors stay in English for
// errors.Is, this is just how it reads to the admin.
func dateSkipReason(dateRaw string, err error) string {
	switch {
	case errors.Is(err, parse.ErrDateTooFarAhead):
		return fmt.Sprintf("дата %q слишком далеко вперёд (больше 18 месяцев)", dateRaw)
	default:
		return fmt.Sprintf("дата %q не получается разобрать", dateRaw)
	}
}

func competitionDrifted(existing *model.Competition, date time.Time, endDate *time.Time, city string) bool {
	if !existing.Date.Equal(date) {
		return true
	}

	if !datePtrEqual(existing.EndDate, endDate) {
		return true
	}

	return existing.City == nil || *existing.City != city
}

func datePtrEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return a.Equal(*b)
}

func startOfDayUTC(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func countByCountry(events []parse.Event) map[string]int {
	counts := make(map[string]int)
	for _, e := range events {
		counts[e.CountryCode]++
	}

	return counts
}
