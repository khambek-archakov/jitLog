package tgbotapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	gateway "github.com/khambek-archakov/jitLog/internal/gateway/tgbotapi"
	"github.com/khambek-archakov/jitLog/internal/model"
)

func TestFiles_Download(t *testing.T) {
	t.Parallel()

	const (
		token    = "111:SECRET-TOKEN"
		maxBytes = 10
	)

	found := func(filePath string) func(*Mocktransport) {
		return func(transport *Mocktransport) {
			result, err := json.Marshal(tgbotapi.File{FileID: "f-1", FilePath: filePath})
			require.NoError(t, err)

			transport.EXPECT().
				Request(tgbotapi.FileConfig{FileID: "f-1"}).
				Return(&tgbotapi.APIResponse{Ok: true, Result: result}, nil)
		}
	}

	respond := func(status int, body string) func(*MockhttpClient) {
		return func(client *MockhttpClient) {
			client.EXPECT().Do(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
				assert.Equal(t, "https://api.telegram.org/file/bot"+token+"/documents/file_1.html", req.URL.String())

				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
		}
	}

	noDownload := func(*MockhttpClient) {}

	tests := []struct {
		name     string
		locate   func(*Mocktransport)
		download func(*MockhttpClient)
		expected func(t *testing.T, data []byte, err error)
	}{
		{
			name:     "a file right at the limit",
			locate:   found("documents/file_1.html"),
			download: respond(http.StatusOK, "0123456789"),
			expected: func(t *testing.T, data []byte, err error) {
				require.NoError(t, err)
				assert.Equal(t, "0123456789", string(data))
			},
		},
		{
			name:     "a file over the limit, whatever size was claimed",
			locate:   found("documents/file_1.html"),
			download: respond(http.StatusOK, "0123456789+"),
			expected: func(t *testing.T, _ []byte, err error) {
				assert.ErrorIs(t, err, model.ErrFileTooLarge)
			},
		},
		{
			name: "a file over Telegram's own limit",
			locate: func(transport *Mocktransport) {
				transport.EXPECT().Request(gomock.Any()).
					Return(nil, &tgbotapi.Error{Code: 400, Message: "Bad Request: file is too big"})
			},
			download: noDownload,
			expected: func(t *testing.T, _ []byte, err error) {
				assert.ErrorIs(t, err, model.ErrFileTooLarge)
			},
		},
		{
			name: "Telegram doesn't give the file",
			locate: func(transport *Mocktransport) {
				transport.EXPECT().Request(gomock.Any()).Return(nil, errors.New("fail"))
			},
			download: noDownload,
			expected: func(t *testing.T, _ []byte, err error) {
				require.Error(t, err)
				assert.NotErrorIs(t, err, model.ErrFileTooLarge)
			},
		},
		{
			name:     "an error page isn't the file",
			locate:   found("documents/file_1.html"),
			download: respond(http.StatusNotFound, "not found"),
			expected: func(t *testing.T, data []byte, err error) {
				require.Error(t, err)
				assert.Empty(t, data)
				assert.NotContains(t, err.Error(), "SECRET")
			},
		},
		{
			name:   "a failed download",
			locate: found("documents/file_1.html"),
			download: func(client *MockhttpClient) {
				client.EXPECT().Do(gomock.Any()).Return(nil, &url.Error{Op: "Get", URL: "x", Err: errors.New("fail")})
			},
			expected: func(t *testing.T, _ []byte, err error) {
				assert.Error(t, err)
			},
		},
		{
			name:     "a path that makes no valid URL doesn't leak the token",
			locate:   found("documents/\x7f.html"),
			download: noDownload,
			expected: func(t *testing.T, _ []byte, err error) {
				require.Error(t, err)
				assert.NotContains(t, err.Error(), "SECRET")
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			transport, client := NewMocktransport(ctrl), NewMockhttpClient(ctrl)

			tc.locate(transport)
			tc.download(client)

			data, err := gateway.NewFiles(transport, token, client).Download(context.Background(), "f-1", maxBytes)

			tc.expected(t, data, err)
		})
	}
}
