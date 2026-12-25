package upload

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/ajp"
)

const howToText = "Открой в браузере " + ajp.SourceURL + ", сохрани страницу как «только HTML» " +
	"(не «полностью» и не веб-архив) и пришли файл сюда."

const tooLargeText = "Файл слишком большой: страница AJP занимает меньше мегабайта.\n\n" + howToText

// maxSkippedItems caps the list of skipped cards.
const maxSkippedItems = 10

// maxDetailsLength keeps the whole message within Telegram's own limit of
// 4096 UTF-16 code units, with room for the lines around the details.
const maxDetailsLength = 3400

func summaryText(fileName string, r *ajp.Report, pending int) string {
	var b strings.Builder

	b.WriteString("Импорт AJP")

	if fileName != "" {
		b.WriteString(": " + fileName)
	}

	fmt.Fprintf(&b, "\n\nКарточек на странице: %d, подходят: %d\n", r.TotalCards, r.Matched)

	if len(r.Created) == 0 && len(r.Diffs) == 0 {
		b.WriteString("Ничего нового нет")
	} else {
		fmt.Fprintf(&b, "Новых: %d, изменились: %d", len(r.Created), len(r.Diffs))
	}

	if len(r.Skipped) > 0 {
		fmt.Fprintf(&b, ", пропущено: %d", len(r.Skipped))
	}

	b.WriteString(clip(detailsText(r), maxDetailsLength))

	if pending > 0 {
		fmt.Fprintf(&b, "\n\nЖдут решения: %d", pending)

		if pending > len(r.Created) {
			b.WriteString(" (вместе с прошлыми импортами)")
		}
	}

	return b.String()
}

func detailsText(r *ajp.Report) string {
	var b strings.Builder

	if len(r.Created) > 0 {
		b.WriteString("\n\nНовые:" + ajp.FormatCompetitions(r.Created))
	}

	if len(r.Skipped) > 0 {
		b.WriteString("\n\nПропущены:")

		for i, s := range r.Skipped {
			if i == maxSkippedItems {
				fmt.Fprintf(&b, "\n…и ещё %d", len(r.Skipped)-i)
				break
			}

			fmt.Fprintf(&b, "\n• %s — %s", s.Name, s.Reason)
		}
	}

	if len(r.UntranslatedCities) > 0 {
		b.WriteString("\n\nГорода без перевода: " + strings.Join(r.UntranslatedCities, ", "))
	}

	return b.String()
}

// clip cuts s down to limit UTF-16 code units — the unit Telegram counts
// a message's length in.
func clip(s string, limit int) string {
	length := 0

	for i, r := range s {
		length += utf16.RuneLen(r)
		if length > limit {
			return s[:i] + "…"
		}
	}

	return s
}
