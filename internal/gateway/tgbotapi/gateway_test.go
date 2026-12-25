package tgbotapi_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	gateway "github.com/khambek-archakov/jitLog/internal/gateway/tgbotapi"
	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

const chatID int64 = 777

func TestGateway_Send(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		prepare  func(transport *Mocktransport)
		expected func(t assert.TestingT, err error)
	}{
		{
			name: "success",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(&tgbotapi.APIResponse{}, nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "transport error",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
			},
			expected: func(t assert.TestingT, err error) {
				assert.Error(t, err)
			},
		},

		{
			name: "telegram 403 (bot blocked) is classified as model.ErrUserBlockedBot",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, &tgbotapi.Error{Code: 403, Message: "Forbidden: bot was blocked by the user"})
			},
			expected: func(t assert.TestingT, err error) {
				assert.ErrorIs(t, err, model.ErrUserBlockedBot)
			},
		},

		{
			name: "a different telegram error code is left untouched",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, &tgbotapi.Error{Code: 400, Message: "Bad Request"})
			},
			expected: func(t assert.TestingT, err error) {
				assert.Error(t, err)
				assert.NotErrorIs(t, err, model.ErrUserBlockedBot)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.Send(context.Background(), chatID, "hello")

			tc.expected(t, err)
		})
	}
}

func TestGateway_SendWithKeyboard(t *testing.T) {
	t.Parallel()

	keyboard := dto.Keyboard{
		dto.Row(dto.Button{Label: "Пропустить", Data: "skip"}),
		dto.Row(
			dto.Button{Label: "Белый", Data: "belt:white"},
			dto.Button{Label: "Синий", Data: "belt:blue"},
		),
	}

	tests := []struct {
		name     string
		prepare  func(transport *Mocktransport)
		expected func(t assert.TestingT, err error)
	}{
		{
			name: "keyboard is translated row by row",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					DoAndReturn(func(c tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
						msg, ok := c.(tgbotapi.MessageConfig)
						require.True(t, ok)

						markup, ok := msg.ReplyMarkup.(tgbotapi.InlineKeyboardMarkup)
						require.True(t, ok)
						require.Len(t, markup.InlineKeyboard, 2)

						assert.Equal(t, "Пропустить", markup.InlineKeyboard[0][0].Text)
						assert.Equal(t, "skip", *markup.InlineKeyboard[0][0].CallbackData)

						assert.Equal(t, "Белый", markup.InlineKeyboard[1][0].Text)
						assert.Equal(t, "belt:white", *markup.InlineKeyboard[1][0].CallbackData)
						assert.Equal(t, "Синий", markup.InlineKeyboard[1][1].Text)
						assert.Equal(t, "belt:blue", *markup.InlineKeyboard[1][1].CallbackData)

						return &tgbotapi.APIResponse{}, nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "transport error",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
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

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.SendWithKeyboard(context.Background(), chatID, "pick one", keyboard)

			tc.expected(t, err)
		})
	}
}

func TestGateway_SendWithKeyboardReturningID(t *testing.T) {
	t.Parallel()

	keyboard := dto.Keyboard{dto.Row(dto.Button{Label: "✅", Data: "ok"})}

	tests := []struct {
		name     string
		prepare  func(transport *Mocktransport)
		expected func(t assert.TestingT, id int, err error)
	}{
		{
			name: "returns the sent message's own id",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(&tgbotapi.APIResponse{Result: []byte(`{"message_id": 4242, "date": 0, "chat": {"id": 777}}`)}, nil)
			},
			expected: func(t assert.TestingT, id int, err error) {
				assert.NoError(t, err)
				assert.Equal(t, 4242, id)
			},
		},

		{
			name: "telegram 403 is classified as model.ErrUserBlockedBot",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, &tgbotapi.Error{Code: 403, Message: "Forbidden"})
			},
			expected: func(t assert.TestingT, id int, err error) {
				assert.ErrorIs(t, err, model.ErrUserBlockedBot)
			},
		},

		{
			name: "transport error",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
			},
			expected: func(t assert.TestingT, id int, err error) {
				assert.Error(t, err)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			id, err := g.SendWithKeyboardReturningID(context.Background(), chatID, "pick one", keyboard)

			tc.expected(t, id, err)
		})
	}
}

func TestGateway_EditMessageWithKeyboard(t *testing.T) {
	t.Parallel()

	const messageID = 555

	keyboard := dto.Keyboard{
		dto.Row(dto.Button{Label: "Отмена", Data: "cancel"}),
	}

	tests := []struct {
		name     string
		prepare  func(transport *Mocktransport)
		expected func(t assert.TestingT, err error)
	}{
		{
			name: "success",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					DoAndReturn(func(c tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
						edit, ok := c.(tgbotapi.EditMessageTextConfig)
						require.True(t, ok)
						assert.Equal(t, chatID, edit.ChatID)
						assert.Equal(t, messageID, edit.MessageID)

						return &tgbotapi.APIResponse{}, nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "transport error",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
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

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.EditMessageWithKeyboard(context.Background(), chatID, messageID, "new text", keyboard)

			tc.expected(t, err)
		})
	}
}

func TestGateway_EditMessageWithKeyboardMarkdown(t *testing.T) {
	t.Parallel()

	const messageID = 555

	keyboard := dto.Keyboard{
		dto.Row(dto.Button{Label: "Отмена", Data: "cancel"}),
	}

	tests := []struct {
		name     string
		prepare  func(transport *Mocktransport)
		expected func(t assert.TestingT, err error)
	}{
		{
			name: "success, sets the MarkdownV2 parse mode",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					DoAndReturn(func(c tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
						edit, ok := c.(tgbotapi.EditMessageTextConfig)
						require.True(t, ok)
						assert.Equal(t, chatID, edit.ChatID)
						assert.Equal(t, messageID, edit.MessageID)
						assert.Equal(t, tgbotapi.ModeMarkdownV2, edit.ParseMode)

						return &tgbotapi.APIResponse{}, nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "transport error",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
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

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.EditMessageWithKeyboardMarkdown(context.Background(), chatID, messageID, "*bold*", keyboard)

			tc.expected(t, err)
		})
	}
}

func TestGateway_SendAnimationWithKeyboard(t *testing.T) {
	t.Parallel()

	keyboard := dto.Keyboard{
		dto.Row(
			dto.Button{Label: "Привет!", Data: "winback:hi"},
			dto.Button{Label: "Вот давай без гифок", Data: "winback:off"},
		),
	}

	tests := []struct {
		name     string
		prepare  func(transport *Mocktransport)
		expected func(t assert.TestingT, err error)
	}{
		{
			name: "success",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					DoAndReturn(func(c tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
						anim, ok := c.(tgbotapi.AnimationConfig)
						require.True(t, ok)
						assert.Equal(t, chatID, anim.ChatID)
						assert.Equal(t, "Привет!", anim.Caption)

						markup, ok := anim.ReplyMarkup.(tgbotapi.InlineKeyboardMarkup)
						require.True(t, ok)
						require.Len(t, markup.InlineKeyboard, 1)
						assert.Equal(t, "winback:hi", *markup.InlineKeyboard[0][0].CallbackData)
						assert.Equal(t, "winback:off", *markup.InlineKeyboard[0][1].CallbackData)

						return &tgbotapi.APIResponse{}, nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "telegram 403 is classified as model.ErrUserBlockedBot",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, &tgbotapi.Error{Code: 403, Message: "Forbidden"})
			},
			expected: func(t assert.TestingT, err error) {
				assert.ErrorIs(t, err, model.ErrUserBlockedBot)
			},
		},

		{
			name: "transport error",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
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

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.SendAnimationWithKeyboard(context.Background(), chatID, "file-id-123", "Привет!", keyboard)

			tc.expected(t, err)
		})
	}
}

func TestGateway_SendPhotoWithKeyboard(t *testing.T) {
	t.Parallel()

	keyboard := dto.Keyboard{dto.Row(dto.Button{Label: "← Главное меню", Data: "menu:back"})}
	photo := []byte{0x89, 0x50, 0x4E, 0x47} // a PNG magic-number stub, never actually decoded here.

	tests := []struct {
		name     string
		prepare  func(transport *Mocktransport)
		expected func(t assert.TestingT, err error)
	}{
		{
			name: "success",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					DoAndReturn(func(c tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
						photoCfg, ok := c.(tgbotapi.PhotoConfig)
						require.True(t, ok)
						assert.Equal(t, chatID, photoCfg.ChatID)
						assert.Equal(t, "Подпись", photoCfg.Caption)

						fb, ok := photoCfg.File.(tgbotapi.FileBytes)
						require.True(t, ok)
						assert.Equal(t, "share.png", fb.Name)
						assert.Equal(t, photo, fb.Bytes)

						markup, ok := photoCfg.ReplyMarkup.(tgbotapi.InlineKeyboardMarkup)
						require.True(t, ok)
						assert.Equal(t, "menu:back", *markup.InlineKeyboard[0][0].CallbackData)

						return &tgbotapi.APIResponse{}, nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "transport error",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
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

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.SendPhotoWithKeyboard(context.Background(), chatID, photo, "share.png", "Подпись", keyboard)

			tc.expected(t, err)
		})
	}
}

func TestGateway_SendUploadPhotoAction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		prepare  func(transport *Mocktransport)
		expected func(t assert.TestingT, err error)
	}{
		{
			name: "success",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					DoAndReturn(func(c tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
						action, ok := c.(tgbotapi.ChatActionConfig)
						require.True(t, ok)
						assert.Equal(t, chatID, action.ChatID)
						assert.Equal(t, tgbotapi.ChatUploadPhoto, action.Action)

						return &tgbotapi.APIResponse{}, nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "transport error",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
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

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.SendUploadPhotoAction(context.Background(), chatID)

			tc.expected(t, err)
		})
	}
}

func TestGateway_RemoveKeyboard(t *testing.T) {
	t.Parallel()

	const messageID = 555

	tests := []struct {
		name     string
		prepare  func(transport *Mocktransport)
		expected func(t assert.TestingT, err error)
	}{
		{
			name: "success",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					DoAndReturn(func(c tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
						edit, ok := c.(tgbotapi.EditMessageReplyMarkupConfig)
						require.True(t, ok)
						assert.Equal(t, chatID, edit.ChatID)
						assert.Equal(t, messageID, edit.MessageID)
						require.NotNil(t, edit.ReplyMarkup)
						assert.Empty(t, edit.ReplyMarkup.InlineKeyboard)

						return &tgbotapi.APIResponse{}, nil
					})
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name: "transport error",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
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

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.RemoveKeyboard(context.Background(), chatID, messageID)

			tc.expected(t, err)
		})
	}
}

func TestGateway_AnswerCallback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		callbackID string
		prepare    func(transport *Mocktransport)
		expected   func(t assert.TestingT, err error)
	}{
		{
			name:       "blank callback id is a no-op",
			callbackID: "",
			prepare:    func(transport *Mocktransport) {},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name:       "success",
			callbackID: "cb-1",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(&tgbotapi.APIResponse{}, nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name:       "transport error is logged, never returned — it must not abort the scenario",
			callbackID: "cb-1",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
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

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.AnswerCallback(context.Background(), tc.callbackID)

			tc.expected(t, err)
		})
	}
}

func TestGateway_AnswerCallbackWithText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		callbackID string
		prepare    func(transport *Mocktransport)
		expected   func(t assert.TestingT, err error)
	}{
		{
			name:       "blank callback id is a no-op",
			callbackID: "",
			prepare:    func(transport *Mocktransport) {},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name:       "success",
			callbackID: "cb-1",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(&tgbotapi.APIResponse{}, nil)
			},
			expected: func(t assert.TestingT, err error) {
				assert.NoError(t, err)
			},
		},

		{
			name:       "transport error is logged, never returned — it must not abort the scenario",
			callbackID: "cb-1",
			prepare: func(transport *Mocktransport) {
				transport.EXPECT().
					Request(gomock.Any()).
					Return(nil, errors.New("fail"))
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

			mockTransport := NewMocktransport(ctrl)

			tc.prepare(mockTransport)

			g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

			err := g.AnswerCallbackWithText(context.Background(), tc.callbackID, "Скоро!")

			tc.expected(t, err)
		})
	}
}

// A repeat tap on the button behind the current screen asks for an edit that
// changes nothing. Telegram refuses it, but the user already sees the right
// thing.
func TestGateway_EditsTreatNotModifiedAsSuccess(t *testing.T) {
	t.Parallel()

	const notModified = "Bad Request: message is not modified: specified new message content and reply markup are exactly the same"

	edits := map[string]func(g *gateway.Gateway) error{
		"EditMessageWithKeyboard": func(g *gateway.Gateway) error {
			return g.EditMessageWithKeyboard(context.Background(), chatID, 1, "text", nil)
		},
		"EditMessageWithKeyboardMarkdown": func(g *gateway.Gateway) error {
			return g.EditMessageWithKeyboardMarkdown(context.Background(), chatID, 1, "text", nil)
		},
		"RemoveKeyboard": func(g *gateway.Gateway) error {
			return g.RemoveKeyboard(context.Background(), chatID, 1)
		},
	}

	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for message, wantErr := range map[string]bool{
				notModified:                            false,
				"Bad Request: message can't be edited": true,
			} {
				mockTransport := NewMocktransport(gomock.NewController(t))
				mockTransport.EXPECT().Request(gomock.Any()).Return(nil, &tgbotapi.Error{Code: 400, Message: message})

				err := edit(gateway.New(mockTransport, slog.New(slog.DiscardHandler)))

				assert.Equal(t, wantErr, err != nil, message)
			}
		})
	}
}

func TestGateway_RespectsContext(t *testing.T) {
	t.Parallel()

	t.Run("a cancelled context returns immediately instead of waiting for a stalled transport call", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)

		mockTransport := NewMocktransport(ctrl)

		started := make(chan struct{})
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })

		mockTransport.EXPECT().
			Request(gomock.Any()).
			DoAndReturn(func(tgbotapi.Chattable) (*tgbotapi.APIResponse, error) {
				close(started) // prove the call genuinely started before ctx fires

				<-release // never sent during this test — simulates a stalled call

				return &tgbotapi.APIResponse{}, nil
			})

		g := gateway.New(mockTransport, slog.New(slog.DiscardHandler))

		ctx, cancel := context.WithCancel(context.Background())

		// Cancel only once the transport call is confirmed in-flight —
		// cancelling upfront would race the goroutine that calls
		// bot.Request, since ctx.Done() could already be selected before
		// that goroutine is even scheduled.
		go func() {
			<-started
			cancel()
		}()

		start := time.Now()
		err := g.Send(ctx, chatID, "hello")

		assert.ErrorIs(t, err, context.Canceled)
		assert.Less(t, time.Since(start), time.Second)
	})
}
