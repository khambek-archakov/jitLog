package tgbotapi

import (
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// toInlineKeyboard converts k, including an empty one — that's how a
// message's keyboard gets removed. The struct is built directly rather
// than through tgbotapi.NewInlineKeyboardMarkup because that constructor
// turns "no rows" into a nil slice, which serializes as
// {"inline_keyboard":null}; Telegram only accepts an array there.
func toInlineKeyboard(k dto.Keyboard) tgbotapi.InlineKeyboardMarkup {
	rows := make([][]tgbotapi.InlineKeyboardButton, 0, len(k))

	for _, row := range k {
		buttons := make([]tgbotapi.InlineKeyboardButton, 0, len(row))
		for _, b := range row {
			if b.URL != "" {
				buttons = append(buttons, tgbotapi.NewInlineKeyboardButtonURL(b.Label, b.URL))
				continue
			}

			buttons = append(buttons, tgbotapi.NewInlineKeyboardButtonData(b.Label, b.Data))
		}

		rows = append(rows, buttons)
	}

	return tgbotapi.InlineKeyboardMarkup{InlineKeyboard: rows}
}
