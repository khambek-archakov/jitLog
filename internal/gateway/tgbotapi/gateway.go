// Package tgbotapi is the gateway to the Telegram Bot API: the only place
// outside internal/handler/update allowed to import
// github.com/go-telegram-bot-api/telegram-bot-api/v5. Usecase code talks to
// it through Gateway's plain-typed methods (chat/callback IDs, strings,
// dto.Keyboard) and never sees a tgbotapi type.
package tgbotapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// telegramForbidden is the Bot API's own error code for "bot was blocked
// by the user" (and a few other access-revoked cases Telegram folds into
// the same code) — classified here, at the one place allowed to see a raw
// tgbotapi.Error, into model.ErrUserBlockedBot so every other package only
// ever deals with a transport-agnostic sentinel.
const telegramForbidden = 403

// telegramNotModified is part of the description Telegram sends (with a
// plain 400, no code of its own) when an edit would leave the message
// exactly as it already is — a repeat tap on the button that produced the
// current screen.
const telegramNotModified = "message is not modified"

// classify turns a raw transport error into model.ErrUserBlockedBot when
// it's Telegram reporting code 403, leaving every other error (network
// failures, other API error codes) untouched.
func classify(err error) error {
	var tgErr *tgbotapi.Error
	if errors.As(err, &tgErr) && tgErr.Code == telegramForbidden {
		return model.ErrUserBlockedBot
	}

	return err
}

// isNotModified reports whether err is Telegram refusing a no-op edit —
// the message already shows what the caller wanted, so every edit method
// below treats it as success.
func isNotModified(err error) bool {
	var tgErr *tgbotapi.Error

	return errors.As(err, &tgErr) && strings.Contains(tgErr.Message, telegramNotModified)
}

// Gateway wraps a transport for sending messages and answering callbacks.
type Gateway struct {
	bot    transport
	logger *slog.Logger
}

func New(bot transport, logger *slog.Logger) *Gateway {
	return &Gateway{bot: bot, logger: logger}
}

// Send sends a plain text message.
func (g *Gateway) Send(ctx context.Context, chatID int64, text string) error {
	_, err := request(ctx, g.bot, tgbotapi.NewMessage(chatID, text))
	if err != nil {
		return fmt.Errorf("send message: %w", classify(err))
	}

	return nil
}

// SendWithKeyboard sends a text message with an inline keyboard attached.
func (g *Gateway) SendWithKeyboard(ctx context.Context, chatID int64, text string, keyboard dto.Keyboard) error {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ReplyMarkup = toInlineKeyboard(keyboard)

	_, err := request(ctx, g.bot, msg)
	if err != nil {
		return fmt.Errorf("send message: %w", classify(err))
	}

	return nil
}

// SendWithKeyboardReturningID sends a text message with an inline
// keyboard attached, like SendWithKeyboard, but also returns the sent
// message's own ID — internal/usecase/reminder's post-session nudge needs
// it to strip that message's keyboard later, once a newer reminder
// supersedes it.
func (g *Gateway) SendWithKeyboardReturningID(
	ctx context.Context, chatID int64, text string, keyboard dto.Keyboard,
) (int, error) {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ReplyMarkup = toInlineKeyboard(keyboard)

	resp, err := request(ctx, g.bot, msg)
	if err != nil {
		return 0, fmt.Errorf("send message: %w", classify(err))
	}

	var sent tgbotapi.Message
	if err := json.Unmarshal(resp.Result, &sent); err != nil {
		return 0, fmt.Errorf("parse sent message: %w", err)
	}

	return sent.MessageID, nil
}

// EditMessageWithKeyboard rewrites an already-sent message's text and
// keyboard in place (e.g. paging a calendar) instead of sending a new one.
func (g *Gateway) EditMessageWithKeyboard(
	ctx context.Context, chatID int64, messageID int, text string, keyboard dto.Keyboard,
) error {
	edit := tgbotapi.NewEditMessageTextAndMarkup(chatID, messageID, text, toInlineKeyboard(keyboard))

	_, err := request(ctx, g.bot, edit)
	if err != nil && !isNotModified(err) {
		return fmt.Errorf("edit message: %w", classify(err))
	}

	return nil
}

// SendUploadPhotoAction tells the chat "the bot is preparing a photo" —
// the brief spinner Telegram shows while a SendPhotoWithKeyboard call is
// still rendering/uploading. Best-effort UX only, never fatal to the
// caller on its own.
func (g *Gateway) SendUploadPhotoAction(ctx context.Context, chatID int64) error {
	_, err := request(ctx, g.bot, tgbotapi.NewChatAction(chatID, tgbotapi.ChatUploadPhoto))
	if err != nil {
		return fmt.Errorf("send chat action: %w", classify(err))
	}

	return nil
}

// SendPhotoWithKeyboard sends photo (already-encoded image bytes — PNG,
// JPEG, whatever Telegram accepts) straight from memory, no temp file
// ever touches disk, with a caption and an inline keyboard attached.
func (g *Gateway) SendPhotoWithKeyboard(
	ctx context.Context, chatID int64, photo []byte, filename, caption string, keyboard dto.Keyboard,
) error {
	msg := tgbotapi.NewPhoto(chatID, tgbotapi.FileBytes{Name: filename, Bytes: photo})
	msg.Caption = caption
	msg.ReplyMarkup = toInlineKeyboard(keyboard)

	_, err := request(ctx, g.bot, msg)
	if err != nil {
		return fmt.Errorf("send photo: %w", classify(err))
	}

	return nil
}

// EditMessageWithKeyboardMarkdown is EditMessageWithKeyboard, but parses
// text as MarkdownV2 — used only by the stats calendar's own "От"/"До"
// step screens (see internal/usecase/training/stats), to bold the open
// month/year line. Every other screen stays on EditMessageWithKeyboard's
// plain text.
func (g *Gateway) EditMessageWithKeyboardMarkdown(
	ctx context.Context, chatID int64, messageID int, text string, keyboard dto.Keyboard,
) error {
	edit := tgbotapi.NewEditMessageTextAndMarkup(chatID, messageID, text, toInlineKeyboard(keyboard))
	edit.ParseMode = tgbotapi.ModeMarkdownV2

	_, err := request(ctx, g.bot, edit)
	if err != nil && !isNotModified(err) {
		return fmt.Errorf("edit message: %w", classify(err))
	}

	return nil
}

// SendAnimationWithKeyboard sends an animation by its Telegram file ID,
// with a caption and an inline keyboard attached.
func (g *Gateway) SendAnimationWithKeyboard(
	ctx context.Context, chatID int64, fileID, caption string, keyboard dto.Keyboard,
) error {
	anim := tgbotapi.NewAnimation(chatID, tgbotapi.FileID(fileID))
	anim.Caption = caption
	anim.ReplyMarkup = toInlineKeyboard(keyboard)

	_, err := request(ctx, g.bot, anim)
	if err != nil {
		return fmt.Errorf("send animation: %w", classify(err))
	}

	return nil
}

// RemoveKeyboard strips an already-sent message's inline keyboard in
// place, leaving its text/caption untouched — editMessageReplyMarkup works
// the same whether messageID is a plain text message or a media message
// with a caption, so this covers both.
func (g *Gateway) RemoveKeyboard(ctx context.Context, chatID int64, messageID int) error {
	edit := tgbotapi.NewEditMessageReplyMarkup(chatID, messageID, toInlineKeyboard(nil))

	_, err := request(ctx, g.bot, edit)
	if err != nil && !isNotModified(err) {
		return fmt.Errorf("remove keyboard: %w", classify(err))
	}

	return nil
}

// AnswerCallback closes a pending callback query (stops the tap spinner)
// with no visible feedback. A blank callbackID is a no-op, so callers don't
// need to special-case updates that weren't callbacks. Best-effort, see
// AnswerCallbackWithText.
func (g *Gateway) AnswerCallback(ctx context.Context, callbackID string) error {
	return g.AnswerCallbackWithText(ctx, callbackID, "")
}

// AnswerCallbackWithText closes a pending callback query and shows the user
// a short toast.
//
// A failure is only logged, never returned: Telegram accepts an answer for
// a short time only, so after a restart or a slow query it routinely
// replies "query is too old". By then the scenario has usually already
// written its result to the database, and stopping there would leave the
// user with no confirmation of something that did happen. If Telegram is
// really unreachable, the message the scenario sends next reports it.
func (g *Gateway) AnswerCallbackWithText(ctx context.Context, callbackID, text string) error {
	if callbackID == "" {
		return nil
	}

	_, err := request(ctx, g.bot, tgbotapi.NewCallback(callbackID, text))
	if err != nil {
		g.logger.Warn("failed to answer callback", "error", err)
	}

	return nil
}

// request runs c through bot in its own goroutine and races it against
// ctx. tgbotapi's own HTTP client has no context support at all (see
// transport's doc comment) — it can't be told to abort an in-flight
// request — so this can't cancel the call itself. What it does guarantee:
// the caller (and whatever semaphore slot or deadline it's holding, see
// internal/handler/update) is released the moment ctx says to stop,
// instead of blocking for however long the stalled HTTP round-trip takes.
// The abandoned goroutine still exits on its own once that round-trip
// completes or the client's own timeout fires (main.go sets one); its
// result is simply discarded.
func request(ctx context.Context, bot transport, c tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
	type result struct {
		resp *tgbotapi.APIResponse
		err  error
	}

	done := make(chan result, 1)

	go func() {
		resp, err := bot.Request(c)
		done <- result{resp: resp, err: err}
	}()

	select {
	case r := <-done:
		return r.resp, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
