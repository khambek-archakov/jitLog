package update_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/khambek-archakov/jitLog/internal/handler/update"
	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// fakeUseCase is a minimal hand-written update.UseCase — these tests only
// need to prove Handle's own delivery-loop behavior (dispatch, skip empty
// updates, survive a panic), not real routing logic.
type fakeUseCase struct {
	mu      sync.Mutex
	calls   []dto.Input
	lastCtx context.Context
	fn      func(in dto.Input) error
}

func (f *fakeUseCase) Route(ctx context.Context, in dto.Input) error {
	f.mu.Lock()
	f.calls = append(f.calls, in)
	f.lastCtx = ctx
	f.mu.Unlock()

	if f.fn != nil {
		return f.fn(in)
	}

	return nil
}

func (f *fakeUseCase) deadline() (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.lastCtx == nil {
		return time.Time{}, false
	}

	return f.lastCtx.Deadline()
}

func (f *fakeUseCase) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.calls)
}

// routeFunc is an update.UseCase for a test that cares about its own call's
// context.
type routeFunc func(ctx context.Context, in dto.Input) error

func (f routeFunc) Route(ctx context.Context, in dto.Input) error { return f(ctx, in) }

// fakeReplier records what the handler itself tells the user.
type fakeReplier struct {
	mu       sync.Mutex
	answered []string
	sent     []string
}

func (f *fakeReplier) Send(_ context.Context, _ int64, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.sent = append(f.sent, text)

	return nil
}

func (f *fakeReplier) AnswerCallback(_ context.Context, callbackID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.answered = append(f.answered, callbackID)

	return nil
}

func messageUpdate(text string) tgbotapi.Update {
	return messageUpdateFrom(42, text)
}

func messageUpdateFrom(telegramID int64, text string) tgbotapi.Update {
	return tgbotapi.Update{
		Message: &tgbotapi.Message{
			MessageID: 1,
			From:      &tgbotapi.User{ID: telegramID},
			Chat:      &tgbotapi.Chat{ID: telegramID},
			Text:      text,
		},
	}
}

func TestHandler_Handle(t *testing.T) {
	t.Parallel()

	t.Run("each update gets a bounded deadline, so a hung call can't hold its slot forever", func(t *testing.T) {
		t.Parallel()

		uc := &fakeUseCase{}
		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		updates := make(chan tgbotapi.Update, 1)
		updates <- messageUpdate("hi")

		ctx, cancel := context.WithCancel(context.Background())
		go h.Handle(ctx, updates)

		require.Eventually(t, func() bool {
			_, ok := uc.deadline()
			return ok
		}, time.Second, time.Millisecond)

		deadline, _ := uc.deadline()
		assert.WithinDuration(t, time.Now().Add(35*time.Second), deadline, 5*time.Second)

		cancel()
	})

	t.Run("dispatches a message update to the use case", func(t *testing.T) {
		t.Parallel()

		uc := &fakeUseCase{}
		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		updates := make(chan tgbotapi.Update, 1)
		updates <- messageUpdate("hi")

		ctx, cancel := context.WithCancel(context.Background())
		go h.Handle(ctx, updates)

		require.Eventually(t, func() bool { return uc.callCount() == 1 }, time.Second, time.Millisecond)

		cancel()
	})

	t.Run("an empty update (neither message nor callback) is never routed", func(t *testing.T) {
		t.Parallel()

		uc := &fakeUseCase{}
		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		updates := make(chan tgbotapi.Update, 2)
		updates <- tgbotapi.Update{}
		updates <- messageUpdate("hi")

		ctx, cancel := context.WithCancel(context.Background())
		go h.Handle(ctx, updates)

		require.Eventually(t, func() bool { return uc.callCount() == 1 }, time.Second, time.Millisecond)

		cancel()
	})

	t.Run("a callback whose originating message Telegram omitted doesn't crash the handler", func(t *testing.T) {
		t.Parallel()

		uc := &fakeUseCase{}
		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		updates := make(chan tgbotapi.Update, 1)
		updates <- tgbotapi.Update{
			CallbackQuery: &tgbotapi.CallbackQuery{ID: "cb-1", From: &tgbotapi.User{ID: 42}, Message: nil},
		}

		ctx, cancel := context.WithCancel(context.Background())

		assert.NotPanics(t, func() {
			go h.Handle(ctx, updates)
			require.Eventually(t, func() bool { return uc.callCount() == 1 }, time.Second, time.Millisecond)
		})

		cancel()
	})

	t.Run("a panic while routing one update doesn't stop the handler from processing the next", func(t *testing.T) {
		t.Parallel()

		var calls int32

		uc := &fakeUseCase{fn: func(dto.Input) error {
			n := atomic.AddInt32(&calls, 1)
			if n == 1 {
				panic("boom")
			}

			return nil
		}}

		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		updates := make(chan tgbotapi.Update, 2)
		updates <- messageUpdate("first, panics")
		updates <- messageUpdate("second, should still run")

		ctx, cancel := context.WithCancel(context.Background())
		go h.Handle(ctx, updates)

		require.Eventually(t, func() bool { return atomic.LoadInt32(&calls) == 2 }, time.Second, time.Millisecond)

		cancel()
	})

	t.Run("an error from the use case is logged, not panicked on", func(t *testing.T) {
		t.Parallel()

		uc := &fakeUseCase{fn: func(dto.Input) error { return errors.New("fail") }}
		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		updates := make(chan tgbotapi.Update, 1)
		updates <- messageUpdate("hi")

		ctx, cancel := context.WithCancel(context.Background())

		assert.NotPanics(t, func() {
			go h.Handle(ctx, updates)
			require.Eventually(t, func() bool { return uc.callCount() == 1 }, time.Second, time.Millisecond)
		})

		cancel()
	})

	t.Run("the same user's own updates are serialized, never running concurrently", func(t *testing.T) {
		t.Parallel()

		var inFlight int32
		var sawOverlap int32

		uc := &fakeUseCase{fn: func(dto.Input) error {
			if atomic.AddInt32(&inFlight, 1) > 1 {
				atomic.StoreInt32(&sawOverlap, 1)
			}

			time.Sleep(20 * time.Millisecond)

			atomic.AddInt32(&inFlight, -1)

			return nil
		}}

		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		const n = 5

		updates := make(chan tgbotapi.Update, n)
		for i := 0; i < n; i++ {
			updates <- messageUpdateFrom(42, "hi")
		}

		ctx, cancel := context.WithCancel(context.Background())
		go h.Handle(ctx, updates)

		require.Eventually(t, func() bool { return uc.callCount() == n }, 2*time.Second, time.Millisecond)

		assert.Zero(t, atomic.LoadInt32(&sawOverlap), "this user's own updates should never run at the same time")

		cancel()
	})

	t.Run("different users' updates run concurrently, not serialized against each other", func(t *testing.T) {
		t.Parallel()

		const n = 5

		release := make(chan struct{})
		t.Cleanup(func() { close(release) })

		var started int32

		uc := &fakeUseCase{fn: func(dto.Input) error {
			atomic.AddInt32(&started, 1)
			<-release

			return nil
		}}

		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		updates := make(chan tgbotapi.Update, n)
		for i := int64(0); i < n; i++ {
			updates <- messageUpdateFrom(i+1, "hi")
		}

		ctx, cancel := context.WithCancel(context.Background())
		go h.Handle(ctx, updates)

		// All n belong to different users, so none of them should be stuck
		// waiting on another one's per-user lock — they should all start
		// (and then block on release, proving they're genuinely concurrent,
		// not just quick) well within the timeout.
		require.Eventually(t, func() bool { return atomic.LoadInt32(&started) == n }, time.Second, time.Millisecond)

		cancel()
	})

	t.Run("stops reading once ctx is cancelled", func(t *testing.T) {
		t.Parallel()

		uc := &fakeUseCase{}
		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		updates := make(chan tgbotapi.Update)

		ctx, cancel := context.WithCancel(context.Background())

		done := make(chan struct{})
		go func() {
			h.Handle(ctx, updates)
			close(done)
		}()

		cancel()

		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("Handle did not return after ctx was cancelled")
		}
	})
}

// runToCompletion feeds the handler every update at once and shuts it down
// right away: Handle must still process all of them before returning.
func runToCompletion(t *testing.T, h *update.Handler, all ...tgbotapi.Update) {
	t.Helper()

	updates := make(chan tgbotapi.Update, len(all))
	for _, upd := range all {
		updates <- upd
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})

	go func() {
		h.Handle(ctx, updates)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Handle did not return")
	}
}

func TestHandler_Shutdown(t *testing.T) {
	t.Parallel()

	t.Run("updates already received are processed before Handle returns", func(t *testing.T) {
		t.Parallel()

		var processed, cancelled atomic.Int32

		h := update.New(routeFunc(func(ctx context.Context, _ dto.Input) error {
			time.Sleep(5 * time.Millisecond)

			if ctx.Err() != nil {
				cancelled.Add(1)
			}

			processed.Add(1)

			return nil
		}), &fakeReplier{}, slog.New(slog.DiscardHandler))

		runToCompletion(
			t, h, messageUpdateFrom(1, "a"), messageUpdateFrom(1, "b"), messageUpdateFrom(2, "c"), messageUpdateFrom(3, "d"),
		)

		assert.EqualValues(t, 4, processed.Load())
		assert.Zero(t, cancelled.Load(), "shutting down must not cancel work in progress")
	})
}

func TestHandler_Queueing(t *testing.T) {
	t.Parallel()

	t.Run("one user's updates are processed in the order they arrived", func(t *testing.T) {
		t.Parallel()

		uc := &fakeUseCase{}
		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		const n = 50

		all := make([]tgbotapi.Update, 0, n)
		want := make([]string, 0, n)

		for i := range n {
			text := strconv.Itoa(i)
			all = append(all, messageUpdate(text))
			want = append(want, text)
		}

		runToCompletion(t, h, all...)

		got := make([]string, 0, n)
		for _, in := range uc.calls {
			got = append(got, in.Text)
		}

		assert.Equal(t, want, got)
	})

	t.Run("one user's flood holds nobody else up", func(t *testing.T) {
		t.Parallel()

		const flooder, other int64 = 1, 2

		release := make(chan struct{})
		otherDone := make(chan struct{})

		uc := &fakeUseCase{fn: func(in dto.Input) error {
			if in.TelegramID == other {
				close(otherDone)
				return nil
			}

			<-release

			return nil
		}}

		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		// Several times more than there are processing slots.
		const flood = 90

		updates := make(chan tgbotapi.Update, flood+1)
		for range flood {
			updates <- messageUpdateFrom(flooder, "hi")
		}

		updates <- messageUpdateFrom(other, "hi")

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		go h.Handle(ctx, updates)

		select {
		case <-otherDone:
		case <-time.After(2 * time.Second):
			t.Error("the other user is still waiting")
		}

		close(release)
	})

	t.Run("a burst past the per-user limit is dropped, not kept in memory", func(t *testing.T) {
		t.Parallel()

		release := make(chan struct{})
		uc := &fakeUseCase{fn: func(dto.Input) error { <-release; return nil }}
		h := update.New(uc, &fakeReplier{}, slog.New(slog.DiscardHandler))

		const burst = 500

		updates := make(chan tgbotapi.Update, burst)
		for range burst {
			updates <- messageUpdate("hi")
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		done := make(chan struct{})

		go func() {
			h.Handle(ctx, updates)
			close(done)
		}()

		require.Eventually(t, func() bool { return len(updates) == 0 }, time.Second, time.Millisecond)
		close(release)
		<-done

		// The limit itself, plus the one that may have been picked up
		// while the rest were still arriving.
		assert.GreaterOrEqual(t, uc.callCount(), 100)
		assert.LessOrEqual(t, uc.callCount(), 101)
	})
}

func TestHandler_FailureReply(t *testing.T) {
	t.Parallel()

	const failureText = "Что-то пошло не так 😕\nПопробуй ещё раз чуть позже."

	callback := tgbotapi.Update{CallbackQuery: &tgbotapi.CallbackQuery{
		ID: "cb-1", From: &tgbotapi.User{ID: 42}, Message: &tgbotapi.Message{MessageID: 1, Chat: &tgbotapi.Chat{ID: 42}},
	}}

	tests := []struct {
		name         string
		upd          tgbotapi.Update
		fn           func(dto.Input) error
		wantSent     []string
		wantAnswered []string
	}{
		{
			name: "success adds nothing",
			upd:  callback,
			fn:   func(dto.Input) error { return nil },
		},
		{
			name:         "an error is reported and the button stops spinning",
			upd:          callback,
			fn:           func(dto.Input) error { return errors.New("fail") },
			wantSent:     []string{failureText},
			wantAnswered: []string{"cb-1"},
		},
		{
			name:         "a panic is reported the same way",
			upd:          callback,
			fn:           func(dto.Input) error { panic("boom") },
			wantSent:     []string{failureText},
			wantAnswered: []string{"cb-1"},
		},
		{
			name: "someone who blocked the bot isn't written to",
			upd:  messageUpdate("hi"),
			fn:   func(dto.Input) error { return fmt.Errorf("send: %w", model.ErrUserBlockedBot) },
		},
		{
			name:         "a callback without its message has no chat to write to, but is still answered",
			upd:          tgbotapi.Update{CallbackQuery: &tgbotapi.CallbackQuery{ID: "cb-2", From: &tgbotapi.User{ID: 42}}},
			fn:           func(dto.Input) error { return errors.New("fail") },
			wantAnswered: []string{"cb-2"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			replier := &fakeReplier{}
			h := update.New(&fakeUseCase{fn: tc.fn}, replier, slog.New(slog.DiscardHandler))

			runToCompletion(t, h, tc.upd)

			assert.Equal(t, tc.wantSent, replier.sent)
			assert.Equal(t, tc.wantAnswered, replier.answered)
		})
	}
}
