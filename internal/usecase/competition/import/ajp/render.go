package ajp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/info"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// callbackModeratePrefix mirrors competition/moderate's own private
// constant — every button built here is handled there, unchanged,
// regardless of which message (this import's own, or a user's
// competition/submit) it was rendered into.
const callbackModeratePrefix = "competition:moderate:"

const (
	callbackApproveAll = callbackModeratePrefix + "ajp:approve_all"
	callbackReviewZero = callbackModeratePrefix + "ajp:review:0"
)

// maxListedItems caps the list of new competitions in one message, to stay
// well within Telegram's own 4096-character limit.
const maxListedItems = 30

// notifyNew tells the admin about new competitions: a single one comes with
// its own moderation buttons, several come as a list plus "✅ Одобрить все" /
// "👀 Смотреть по одному". Both of those act on whatever is pending and
// author-less at the moment they're tapped, not just on this list.
//
// Several competitions never share one message with buttons for each: a
// decision on any of them rewrites the message it was made in (see
// competition/moderate), which would take the others' buttons away.
func (im *Importer) notifyNew(ctx context.Context, created []*model.Competition) error {
	switch len(created) {
	case 0:
		return nil
	case 1:
		return im.sendNewCard(ctx, created[0])
	default:
		return im.sendNewList(ctx, created)
	}
}

// NotifyDiffs asks the admin about each detected drift, one message each.
func (im *Importer) NotifyDiffs(ctx context.Context, diffs []DiffNotice) error {
	for _, d := range diffs {
		if err := im.sendDiffNotice(ctx, d); err != nil {
			return err
		}
	}

	return nil
}

func (im *Importer) sendNewCard(ctx context.Context, c *model.Competition) error {
	var text strings.Builder

	text.WriteString("AJP: новое соревнование на проверке\n\n")
	text.WriteString(competitionLine(c))
	im.appendSourceLabel(&text)

	prefix := fmt.Sprintf("%s%d:", callbackModeratePrefix, c.ID)
	kb := dto.Keyboard{
		dto.Row(
			dto.Button{Label: "✅ Одобрить", Data: prefix + "approve"},
			dto.Button{Label: "❌ Отклонить", Data: prefix + "reject"},
		),
		dto.Row(dto.Button{Label: "🔗 Это дубль", Data: prefix + "dup"}),
	}

	return im.bot.SendWithKeyboard(ctx, im.adminChatID, text.String(), kb)
}

func (im *Importer) sendNewList(ctx context.Context, created []*model.Competition) error {
	var text strings.Builder

	fmt.Fprintf(&text, "AJP: новых соревнований на проверке — %d\n", len(created))

	text.WriteString(FormatCompetitions(created))
	im.appendSourceLabel(&text)

	return im.bot.SendWithKeyboard(ctx, im.adminChatID, text.String(), PendingKeyboard())
}

// PendingKeyboard holds the buttons for deciding on everything imported and
// still pending, whichever import it came from.
func PendingKeyboard() dto.Keyboard {
	return dto.Keyboard{
		dto.Row(dto.Button{Label: "✅ Одобрить все", Data: callbackApproveAll}),
		dto.Row(dto.Button{Label: "👀 Смотреть по одному", Data: callbackReviewZero}),
	}
}

// FormatCompetitions lists competitions one per line, each line starting
// with a newline, cut off at maxListedItems.
func FormatCompetitions(competitions []*model.Competition) string {
	var b strings.Builder

	for i, c := range competitions {
		if i == maxListedItems {
			fmt.Fprintf(&b, "\n…и ещё %d", len(competitions)-i)
			break
		}

		fmt.Fprintf(&b, "\n• %s — %s", c.Title, dateLabel(c))
	}

	return b.String()
}

// appendSourceLabel adds "Источник: файл X" under a new-competitions
// message when this run read from a file (see SetSourceLabel) — a diff
// notice never gets this line, only new-competition messages do.
func (im *Importer) appendSourceLabel(text *strings.Builder) {
	if im.sourceLabel == "" {
		return
	}

	fmt.Fprintf(text, "\n\nИсточник: %s", im.sourceLabel)
}

func (im *Importer) sendDiffNotice(ctx context.Context, d DiffNotice) error {
	oldCity := "—"
	if d.Competition.City != nil && *d.Competition.City != "" {
		oldCity = *d.Competition.City
	}

	text := fmt.Sprintf(
		"AJP: расхождение в соревновании\n\n%s\n\nБыло: %s, %s\nСтало: %s, %s",
		d.Competition.Title,
		info.FormatDateRangeCompact(d.Competition.Date, endOrDate(d.Competition.Date, d.Competition.EndDate)), oldCity,
		info.FormatDateRangeCompact(d.ProposedDate, endOrDate(d.ProposedDate, d.ProposedEndDate)), d.ProposedCity,
	)

	prefix := fmt.Sprintf("%sajp:diff:%d:", callbackModeratePrefix, d.Competition.ID)
	kb := dto.Keyboard{
		dto.Row(
			dto.Button{Label: "✏️ Обновить", Data: prefix + "apply"},
			dto.Button{Label: "➡️ Оставить", Data: prefix + "keep"},
		),
	}

	return im.bot.SendWithKeyboard(ctx, im.adminChatID, text, kb)
}

func competitionLine(c *model.Competition) string {
	city := "—"
	if c.City != nil && *c.City != "" {
		city = *c.City
	}

	return fmt.Sprintf("%s\n📅 %s 🏙 %s", c.Title, dateLabel(c), city)
}

func dateLabel(c *model.Competition) string {
	return info.FormatDateRangeCompact(c.Date, endOrDate(c.Date, c.EndDate))
}

func endOrDate(date time.Time, endDate *time.Time) time.Time {
	if endDate != nil {
		return *endDate
	}

	return date
}
