package update

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// maxConcurrentUpdates bounds how many updates are processed at once,
// across all users.
const maxConcurrentUpdates = 32

// maxQueuedPerUser bounds how many of one user's updates may wait behind
// the one being processed. No person taps that fast; past it, the rest of
// the burst is dropped rather than kept in memory.
const maxQueuedPerUser = 100

// updateTimeout caps how long a single update may be processed. Without
// this, a hung downstream call (a stuck DB query, a stalled Telegram API
// request) would hold its slot forever — enough of those and every slot is
// permanently gone, regardless of maxConcurrentUpdates' value. It starts
// once processing does, not while the update is still queued.
const updateTimeout = 35 * time.Second

// failureReplyTimeout bounds the "something went wrong" reply. It gets its
// own budget because the update's own one may be exactly what ran out.
const failureReplyTimeout = 10 * time.Second

const failureText = "Что-то пошло не так 😕\nПопробуй ещё раз чуть позже."

// UseCase is what this handler translates and dispatches updates to — the
// app's router, deciding between onboarding/training/whatever else exists.
type UseCase interface {
	Route(ctx context.Context, in dto.Input) error
}

// Replier is how the handler tells the user their update failed.
type Replier interface {
	Send(ctx context.Context, chatID int64, text string) error
	AnswerCallback(ctx context.Context, callbackID string) error
}

// Handler consumes raw Telegram updates, translates each into a
// transport-neutral dto.Input and dispatches it to the usecase.
type Handler struct {
	useCase UseCase
	replier Replier
	logger  *slog.Logger
	sem     chan struct{}
	workers sync.WaitGroup

	mu     sync.Mutex
	queues map[int64]*userQueue
}

// userQueue holds one user's updates waiting to be processed, in the order
// they arrived. It exists only while a worker is serving it.
type userQueue struct {
	pending    []tgbotapi.Update
	overflowed bool
}

func New(useCase UseCase, replier Replier, logger *slog.Logger) *Handler {
	return &Handler{
		useCase: useCase,
		replier: replier,
		logger:  logger,
		sem:     make(chan struct{}, maxConcurrentUpdates),
		queues:  make(map[int64]*userQueue),
	}
}

// Handle reads from updates until ctx is done, then finishes what it has
// already received — updates still sitting in the channel included — and
// only then returns. Telegram considers all of those delivered and won't
// send them again, so dropping them on a restart would lose them.
//
// Different users' updates run in parallel; the same user's own updates run
// strictly one after another, in order (see serve).
func (h *Handler) Handle(ctx context.Context, updates tgbotapi.UpdatesChannel) {
	defer h.workers.Wait()

	for {
		select {
		case <-ctx.Done():
			h.drain(ctx, updates)
			return

		case upd, ok := <-updates:
			if !ok {
				return
			}

			h.enqueue(ctx, upd)
		}
	}
}

// drain takes whatever is already buffered in updates, without waiting for
// more.
func (h *Handler) drain(ctx context.Context, updates tgbotapi.UpdatesChannel) {
	for {
		select {
		case upd, ok := <-updates:
			if !ok {
				return
			}

			h.enqueue(ctx, upd)

		default:
			return
		}
	}
}

// enqueue adds upd to its sender's queue, starting a worker for that user
// if none is running. It never blocks on processing: an update waiting for
// its own user's previous one holds no slot, so one user's burst can't
// starve everyone else.
func (h *Handler) enqueue(ctx context.Context, upd tgbotapi.Update) {
	id, ok := telegramID(upd)
	if !ok {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	q, running := h.queues[id]
	if !running {
		q = &userQueue{}
		h.queues[id] = q

		h.workers.Go(func() { h.serve(ctx, id, q) })
	}

	if len(q.pending) >= maxQueuedPerUser {
		if !q.overflowed {
			q.overflowed = true
			h.logger.Warn("too many queued updates from one user, dropping the rest", "telegram_id", id)
		}

		return
	}

	q.pending = append(q.pending, upd)
}

// serve processes one user's queue until it's empty.
//
// Running a user's updates one at a time is what the scenarios rely on:
// they read a draft, decide, then write, with no DB-level lock of their
// own, so two updates of the same user in parallel (a double tap) could
// both act on the same stale state and create a duplicate record.
func (h *Handler) serve(ctx context.Context, id int64, q *userQueue) {
	for {
		upd, ok := h.next(id, q)
		if !ok {
			return
		}

		h.sem <- struct{}{}
		h.handle(ctx, upd)
		<-h.sem
	}
}

// next pops the oldest update, or retires the queue once it's empty.
func (h *Handler) next(id int64, q *userQueue) (tgbotapi.Update, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if len(q.pending) == 0 {
		delete(h.queues, id)
		return tgbotapi.Update{}, false
	}

	upd := q.pending[0]
	q.pending = q.pending[1:]

	return upd, true
}

// handle processes a single update. The deferred recover means a bug
// anywhere downstream logs and drops just this one update instead of
// taking down the whole process.
//
// ctx is only used for its values: an update that has started is allowed to
// finish (within updateTimeout) even if the process is shutting down.
func (h *Handler) handle(ctx context.Context, upd tgbotapi.Update) {
	ctx = context.WithoutCancel(ctx)

	var in dto.Input

	defer func() {
		if r := recover(); r != nil {
			h.logger.Error("panic while handling update", "panic", r, "stack", string(debug.Stack()))
			h.replyFailure(ctx, in)
		}
	}()

	routeCtx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()

	in = NewInput(upd)

	err := h.useCase.Route(routeCtx, in)
	if err == nil {
		return
	}

	if errors.Is(err, model.ErrUserBlockedBot) {
		h.logger.Info("user blocked the bot", "telegram_id", in.TelegramID)
		return
	}

	h.logger.Error("failed to handle update", "error", err)
	h.replyFailure(ctx, in)
}

// replyFailure tells the user the action didn't go through — otherwise a
// failed update looks exactly like a dead bot. Best-effort: if Telegram
// itself is what's failing, this fails too and is only logged.
func (h *Handler) replyFailure(ctx context.Context, in dto.Input) {
	ctx, cancel := context.WithTimeout(ctx, failureReplyTimeout)
	defer cancel()

	if err := h.replier.AnswerCallback(ctx, in.CallbackID); err != nil {
		h.logger.Warn("failed to answer callback of a failed update", "error", err)
	}

	// Telegram sometimes omits the message a callback came from, and with
	// it the chat to write to.
	if in.ChatID == 0 {
		return
	}

	if err := h.replier.Send(ctx, in.ChatID, failureText); err != nil {
		h.logger.Warn("failed to report a failed update to the user", "error", err)
	}
}
