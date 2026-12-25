package update

import (
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// NewInput translates a raw Telegram update into the onboarding usecase's
// transport-neutral dto.Input. This is the only place allowed to know about
// tgbotapi.Update.
func NewInput(update tgbotapi.Update) dto.Input {
	in := dto.Input{ChatID: chatID(update)}

	switch {
	case update.Message != nil:
		in.TelegramID = update.Message.From.ID
		in.MessageID = update.Message.MessageID
		in.HasMessage = true
		in.Text = update.Message.Text
		in.Document = document(update.Message)
		in.IsStartCmd = update.Message.IsCommand() && update.Message.Command() == "start"
		if in.IsStartCmd {
			in.StartPayload = update.Message.CommandArguments()
		}
	case update.CallbackQuery != nil:
		in.TelegramID = update.CallbackQuery.From.ID
		in.HasCallback = true
		in.CallbackID = update.CallbackQuery.ID
		in.CallbackData = update.CallbackQuery.Data

		// Telegram omits CallbackQuery.Message when the original message
		// is too old, already deleted, or the callback came from an
		// inline-mode result — MessageID just isn't available then.
		if update.CallbackQuery.Message != nil {
			in.MessageID = update.CallbackQuery.Message.MessageID
		}
	}

	return in
}

// document returns the file attached to msg, or nil. Telegram describes a
// GIF as a document too, for old clients' sake — that's not a file anybody
// meant to send as one.
func document(msg *tgbotapi.Message) *dto.Document {
	if msg.Document == nil || msg.Animation != nil {
		return nil
	}

	return &dto.Document{
		FileID:   msg.Document.FileID,
		Name:     msg.Document.FileName,
		MIMEType: msg.Document.MimeType,
		Size:     int64(msg.Document.FileSize),
	}
}

func chatID(update tgbotapi.Update) int64 {
	if update.Message != nil {
		return update.Message.Chat.ID
	}

	if update.CallbackQuery != nil && update.CallbackQuery.Message != nil {
		return update.CallbackQuery.Message.Chat.ID
	}

	return 0
}

// telegramID extracts the sender's id straight from the raw update — used
// to pick which user's queue it belongs to (see Handler.enqueue). ok is
// false for an update this bot has nothing to do with: neither a message
// nor a callback, or one with no sender.
func telegramID(update tgbotapi.Update) (int64, bool) {
	switch {
	case update.Message != nil && update.Message.From != nil:
		return update.Message.From.ID, true
	case update.CallbackQuery != nil && update.CallbackQuery.From != nil:
		return update.CallbackQuery.From.ID, true
	default:
		return 0, false
	}
}
