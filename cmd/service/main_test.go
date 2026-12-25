package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func TestHealthHandler(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		pingErr error
		want    int
	}{
		"database reachable":   {want: http.StatusOK},
		"database unreachable": {pingErr: errors.New("fail"), want: http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/health", http.NoBody)

			healthHandler(fakePinger{err: tc.pingErr}, slog.New(slog.DiscardHandler))(rec, req)

			assert.Equal(t, tc.want, rec.Code)
		})
	}
}

func TestRunJob_ContainsPanic(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() {
		runJob(context.Background(), slog.New(slog.DiscardHandler), "test", func(context.Context) error { panic("boom") })
	})
}

func TestWaitFor(t *testing.T) {
	t.Parallel()

	t.Run("returns once the work is done", func(t *testing.T) {
		t.Parallel()

		var wg sync.WaitGroup

		wg.Go(func() { time.Sleep(5 * time.Millisecond) })

		assert.NoError(t, waitFor(context.Background(), &wg))
	})

	t.Run("gives up on work that hangs", func(t *testing.T) {
		t.Parallel()

		var wg sync.WaitGroup

		wg.Add(1)
		t.Cleanup(wg.Done)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()

		assert.ErrorIs(t, waitFor(ctx, &wg), context.DeadlineExceeded)
	})
}
