package tgbotapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/khambek-archakov/jitLog/internal/model"
)

// telegramFileTooBig is part of the description Telegram sends (with a
// plain 400) when a file is over its own limit for bots, 20 MB.
const telegramFileTooBig = "file is too big"

// Files downloads files people send to the bot.
type Files struct {
	bot    transport
	token  string
	client httpClient
}

// NewFiles builds Files. client must be this package's own HTTPClient: a
// file's URL holds the bot's token just like every other request's.
func NewFiles(bot transport, token string, client httpClient) *Files {
	return &Files{bot: bot, token: token, client: client}
}

// Download returns a file's content by its Telegram file ID.
// model.ErrFileTooLarge means it's over maxBytes.
func (f *Files) Download(ctx context.Context, fileID string, maxBytes int64) ([]byte, error) {
	resp, err := request(ctx, f.bot, tgbotapi.FileConfig{FileID: fileID})
	if err != nil {
		var tgErr *tgbotapi.Error
		if errors.As(err, &tgErr) && strings.Contains(tgErr.Message, telegramFileTooBig) {
			return nil, model.ErrFileTooLarge
		}

		return nil, fmt.Errorf("get file: %w", err)
	}

	var file tgbotapi.File
	if err := json.Unmarshal(resp.Result, &file); err != nil {
		return nil, fmt.Errorf("parse file: %w", err)
	}

	return f.fetch(ctx, file.Link(f.token), maxBytes)
}

func (f *Files) fetch(ctx context.Context, link string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, fmt.Errorf("build file request: %w", redactToken(err))
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download file: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download file: status %d", resp.StatusCode)
	}

	// One byte over the limit is enough to tell that the file exceeds it.
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read file: %w", err)
	}

	if int64(len(data)) > maxBytes {
		return nil, model.ErrFileTooLarge
	}

	return data, nil
}
