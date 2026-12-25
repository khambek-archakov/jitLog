package tgbotapi

import (
	"errors"
	"net/http"
	"net/url"
	"path"
	"time"
)

// HTTPClient is the http client every tgbotapi.BotAPI in this project must
// be built with (see cmd/service and cmd/cron/competition_import/ajp).
//
// The Bot API carries the bot's token in the URL path itself, and
// net/http puts the whole URL into the text of every transport error — so
// with a bare *http.Client any timeout or DNS failure writes a working
// token to the logs, both through this package's own returned errors and
// through the library's own log.Println in its long-polling loop.
// Redacting here, at the one point every request goes through, covers both.
type HTTPClient struct {
	client *http.Client
}

// NewHTTPClient builds an HTTPClient. timeout is required: tgbotapi's own
// default client has none, so a stalled connection would hang forever. It
// must stay above the long poll's own server-side wait.
func NewHTTPClient(timeout time.Duration) *HTTPClient {
	return &HTTPClient{client: &http.Client{Timeout: timeout}}
}

func (c *HTTPClient) Do(req *http.Request) (*http.Response, error) {
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, redactToken(err)
	}

	return resp, nil
}

// redactToken rewrites a *url.Error's URL so it no longer holds the token,
// keeping everything else (including Unwrap and Timeout) intact.
func redactToken(err error) error {
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		return err
	}

	return &url.Error{Op: urlErr.Op, URL: redactURL(urlErr.URL), Err: urlErr.Err}
}

// redactURL keeps only the host and the method name (the last path
// segment) — enough to tell which call failed.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "[redacted]"
	}

	return u.Scheme + "://" + u.Host + "/bot[redacted]/" + path.Base(u.Path)
}
