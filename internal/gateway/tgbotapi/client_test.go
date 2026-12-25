package tgbotapi_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/khambek-archakov/jitLog/internal/gateway/tgbotapi"
)

func TestHTTPClient_Do(t *testing.T) {
	t.Parallel()

	const token = "111:SECRET-TOKEN"

	t.Run("a transport error never carries the token", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.NotFoundHandler())
		addr := srv.URL
		srv.Close() // nothing listens there anymore — every request fails.

		req, err := http.NewRequest(http.MethodPost, addr+"/bot"+token+"/sendMessage", nil)
		require.NoError(t, err)

		resp, err := tgbotapi.NewHTTPClient(time.Second).Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}

		require.Error(t, err)
		assert.NotContains(t, err.Error(), token)
		assert.NotContains(t, err.Error(), "SECRET")
		assert.Contains(t, err.Error(), "/sendMessage")

		var urlErr *url.Error
		assert.ErrorAs(t, err, &urlErr)
	})

	t.Run("a response passes through untouched", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		}))
		defer srv.Close()

		req, err := http.NewRequest(http.MethodPost, srv.URL+"/bot"+token+"/getMe", nil)
		require.NoError(t, err)

		resp, err := tgbotapi.NewHTTPClient(time.Second).Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusTeapot, resp.StatusCode)
	})
}
