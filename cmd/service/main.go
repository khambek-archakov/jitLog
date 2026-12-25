package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"sync"
	"syscall"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/joho/godotenv"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/khambek-archakov/jitLog/internal/configure"
	tgbotapigateway "github.com/khambek-archakov/jitLog/internal/gateway/tgbotapi"
	updatehandler "github.com/khambek-archakov/jitLog/internal/handler/update"
	competitionrepo "github.com/khambek-archakov/jitLog/internal/repository/competition"
	reminderrepo "github.com/khambek-archakov/jitLog/internal/repository/reminder"
	schedulerepo "github.com/khambek-archakov/jitLog/internal/repository/schedule"
	trainingrepo "github.com/khambek-archakov/jitLog/internal/repository/training"
	userrepo "github.com/khambek-archakov/jitLog/internal/repository/user"
	catalogadd "github.com/khambek-archakov/jitLog/internal/usecase/catalog/add"
	cataloginfo "github.com/khambek-archakov/jitLog/internal/usecase/catalog/info"
	cataloglist "github.com/khambek-archakov/jitLog/internal/usecase/catalog/list"
	competitioncreate "github.com/khambek-archakov/jitLog/internal/usecase/competition/create"
	competitiondelete "github.com/khambek-archakov/jitLog/internal/usecase/competition/delete"
	competitionhistory "github.com/khambek-archakov/jitLog/internal/usecase/competition/history"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/ajp"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/upload"
	competitioninfo "github.com/khambek-archakov/jitLog/internal/usecase/competition/info"
	competitionlist "github.com/khambek-archakov/jitLog/internal/usecase/competition/list"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/moderate"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/submit"
	competitionupdate "github.com/khambek-archakov/jitLog/internal/usecase/competition/update"
	"github.com/khambek-archakov/jitLog/internal/usecase/onboarding"
	"github.com/khambek-archakov/jitLog/internal/usecase/profile"
	"github.com/khambek-archakov/jitLog/internal/usecase/reminder"
	"github.com/khambek-archakov/jitLog/internal/usecase/router"
	"github.com/khambek-archakov/jitLog/internal/usecase/router/chain"
	schedulecreate "github.com/khambek-archakov/jitLog/internal/usecase/schedule/create"
	scheduledelete "github.com/khambek-archakov/jitLog/internal/usecase/schedule/delete"
	scheduleinfo "github.com/khambek-archakov/jitLog/internal/usecase/schedule/info"
	schedulelist "github.com/khambek-archakov/jitLog/internal/usecase/schedule/list"
	scheduleupdate "github.com/khambek-archakov/jitLog/internal/usecase/schedule/update"
	"github.com/khambek-archakov/jitLog/internal/usecase/training/create"
	trainingdelete "github.com/khambek-archakov/jitLog/internal/usecase/training/delete"
	"github.com/khambek-archakov/jitLog/internal/usecase/training/history"
	"github.com/khambek-archakov/jitLog/internal/usecase/training/info"
	"github.com/khambek-archakov/jitLog/internal/usecase/training/stats"
	"github.com/khambek-archakov/jitLog/internal/usecase/training/update"
	"github.com/khambek-archakov/jitLog/internal/usecase/winback"
)

const (
	success = 0
	fail    = 1
)

// reminderInterval is how often the weekly training reminder's and the
// winback nudge's own shared ticker checks every user — see
// internal/usecase/reminder and internal/usecase/winback. Deliberately
// in-process (no separate binary, no systemd unit): both jobs are cheap
// and their own idempotency already tolerates being checked this often.
const reminderInterval = 15 * time.Minute

// telegramTimeout bounds every request to Telegram — see
// tgbotapigateway.NewHTTPClient. Kept above pollTimeout so it never races
// a legitimate long poll.
const telegramTimeout = 45 * time.Second

// pollTimeout is how long Telegram holds a long poll open, in seconds.
const pollTimeout = 30

// shutdownTimeout is how long a stopping process waits for the updates and
// the jobs it has already started. Anything normal finishes in well under
// a second; the limit only matters if Telegram or the database hangs.
const shutdownTimeout = 40 * time.Second

// healthTimeout bounds /health's own database ping.
const healthTimeout = 2 * time.Second

func main() {
	os.Exit(run())
}

func run() int {
	// load env
	_ = godotenv.Load()

	token := os.Getenv("TELEGRAM_TOKEN")
	if token == "" {
		slog.Error("TELEGRAM_TOKEN is not set")
		return fail
	}

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		slog.Error("DATABASE_URL is not set")
		return fail
	}

	adminTelegramIDRaw := os.Getenv("ADMIN_TELEGRAM_ID")
	if adminTelegramIDRaw == "" {
		slog.Error("ADMIN_TELEGRAM_ID is not set")
		return fail
	}

	adminTelegramID, err := strconv.ParseInt(adminTelegramIDRaw, 10, 64)
	if err != nil {
		slog.Error("ADMIN_TELEGRAM_ID is not a valid integer", "error", err)
		return fail
	}

	// winbackAnimationFileID is optional — left empty, internal/usecase/winback
	// falls back to a plain text message (and logs that it did).
	winbackAnimationFileID := os.Getenv("WINBACK_ANIMATION_FILE_ID")

	// logger
	logger := slog.New(
		slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		}),
	)
	slog.SetDefault(logger)

	ctx, cancel := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer cancel()

	// postgres
	DB, err := configure.InitDB(ctx, databaseURL)
	if err != nil {
		logger.Error("failed to configure postgres", "error", err)
		return fail
	}
	defer DB.Close()

	logger.Info("postgres connected")

	// telegram bot
	bot, err := tgbotapi.NewBotAPIWithClient(token, tgbotapi.APIEndpoint, tgbotapigateway.NewHTTPClient(telegramTimeout))
	if err != nil {
		logger.Error("failed to init telegram bot", "error", err)
		return fail
	}

	logger.Info("telegram bot started", "username", bot.Self.UserName)

	users := userrepo.New(DB)
	trainings := trainingrepo.New(DB)
	schedules := schedulerepo.New(DB)
	competitions := competitionrepo.New(DB)
	reminders := reminderrepo.New(DB)
	gateway := tgbotapigateway.New(bot, logger)
	files := tgbotapigateway.NewFiles(bot, token, bot.Client)

	onboardingUseCase := onboarding.New(gateway, users)
	trainingCreateUseCase := create.New(gateway, trainings)
	trainingInfoUseCase := info.New(gateway, trainings)
	trainingHistoryUseCase := history.New(gateway, trainings)
	trainingUpdateUseCase := update.New(gateway, trainings)
	trainingDeleteUseCase := trainingdelete.New(gateway, trainings)
	trainingStatsUseCase := stats.New(gateway, trainings, users)
	profileUseCase := profile.New(gateway, users, users, trainings, logger)
	scheduleCreateUseCase := schedulecreate.New(gateway, schedules)
	scheduleListUseCase := schedulelist.New(gateway, schedules, users)
	scheduleInfoUseCase := scheduleinfo.New(gateway, schedules)
	scheduleUpdateUseCase := scheduleupdate.New(gateway, schedules)
	scheduleDeleteUseCase := scheduledelete.New(gateway, schedules)
	catalogListUseCase := cataloglist.New(gateway, competitions)
	competitionCreateUseCase := competitioncreate.New(gateway, competitions, catalogListUseCase)
	competitionListUseCase := competitionlist.New(gateway, competitions)
	competitionHistoryUseCase := competitionhistory.New(gateway, competitions)
	competitionInfoUseCase := competitioninfo.New(gateway, competitions)
	competitionUpdateUseCase := competitionupdate.New(gateway, competitions)
	competitionDeleteUseCase := competitiondelete.New(gateway, competitions)
	competitionSubmitUseCase := submit.New(gateway, competitions, adminTelegramID)
	competitionModerateUseCase := moderate.New(gateway, competitions, users, adminTelegramID, logger)
	competitionUploadUseCase := upload.New(
		gateway, files,
		ajp.NewImporter(gateway, competitions, adminTelegramID, configure.AJPCountries(), ajp.DefaultCityDictionary()),
		competitions, adminTelegramID,
	)
	catalogInfoUseCase := cataloginfo.New(gateway, competitions)
	catalogAddUseCase := catalogadd.New(gateway, competitions)
	reminderUseCase := reminder.New(gateway, users, schedules, trainings, reminders, logger)
	winbackUseCase := winback.New(gateway, users, reminders, logger, winbackAnimationFileID)

	appChain := chain.New(chain.Dependencies{
		Onboarding:        onboardingUseCase,
		TrainingCreate:    trainingCreateUseCase,
		TrainingInfo:      trainingInfoUseCase,
		TrainingHistory:   trainingHistoryUseCase,
		TrainingUpdate:    trainingUpdateUseCase,
		TrainingDelete:    trainingDeleteUseCase,
		TrainingStats:     trainingStatsUseCase,
		Profile:           profileUseCase,
		ScheduleCreate:    scheduleCreateUseCase,
		ScheduleList:      scheduleListUseCase,
		ScheduleInfo:      scheduleInfoUseCase,
		ScheduleUpdate:    scheduleUpdateUseCase,
		ScheduleDelete:    scheduleDeleteUseCase,
		TrainingDraft:     trainings,
		TrainingEditDraft: trainings,
		ScheduleDraft:     schedules,
		ScheduleEditDraft: schedules,
		ProfileEditDraft:  users,

		CompetitionCreate:     competitionCreateUseCase,
		CompetitionList:       competitionListUseCase,
		CompetitionHistory:    competitionHistoryUseCase,
		CompetitionInfo:       competitionInfoUseCase,
		CompetitionUpdate:     competitionUpdateUseCase,
		CompetitionDelete:     competitionDeleteUseCase,
		CompetitionSubmit:     competitionSubmitUseCase,
		CompetitionModerate:   competitionModerateUseCase,
		CompetitionUpload:     competitionUploadUseCase,
		CompetitionDraft:      competitions,
		CompetitionEditDraft:  competitions,
		CompetitionMergeDraft: competitions,

		CatalogList:      catalogListUseCase,
		CatalogInfo:      catalogInfoUseCase,
		CatalogAdd:       catalogAddUseCase,
		CatalogCityDraft: competitions,

		ReminderDisable: reminderUseCase,
		Winback:         winbackUseCase,
	})
	appRouter := router.New(appChain, users)

	updateHandler := updatehandler.New(appRouter, gateway, logger)

	// prometheus + health server
	httpMux := http.NewServeMux()

	httpMux.Handle("/metrics", promhttp.Handler())

	httpMux.HandleFunc("/health", healthHandler(DB, logger))

	httpServer := &http.Server{
		Addr:              ":8080",
		Handler:           httpMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		logger.Info("http server started", "addr", httpServer.Addr)

		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "error", err)
			cancel()
		}
	}()

	// background work: Telegram updates and the ticked jobs. Both outlive
	// ctx on purpose — see the shutdown sequence below.
	var background sync.WaitGroup

	// weekly training reminder + winback nudge — run once immediately (so
	// a restart mid-send-window doesn't have to wait out a full tick) and
	// then every reminderInterval, sharing one ticker per the winback
	// feature's own spec.
	background.Go(func() {
		ticker := time.NewTicker(reminderInterval)
		defer ticker.Stop()

		for {
			runJob(ctx, logger, "reminder", reminderUseCase.Run)
			runJob(ctx, logger, "winback", winbackUseCase.Run)

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})

	// telegram updates
	updateConfig := tgbotapi.NewUpdate(0)
	updateConfig.Timeout = pollTimeout

	updates := bot.GetUpdatesChan(updateConfig)

	handleCtx, stopHandling := context.WithCancel(context.WithoutCancel(ctx))
	defer stopHandling()

	background.Go(func() { updateHandler.Handle(handleCtx, updates) })

	<-ctx.Done()

	logger.Info("shutdown signal received")

	// The order matters: polling stops first, and only then does the
	// handler drain what's left in the channel. The other way round, one
	// more poll could still confirm updates to Telegram that nobody is
	// left to read.
	bot.StopReceivingUpdates()
	stopHandling()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()

	code := success

	if err := waitFor(shutdownCtx, &background); err != nil {
		logger.Error("background work did not finish in time", "error", err)

		code = fail
	}

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown failed", "error", err)

		code = fail
	}

	logger.Info("application stopped")

	return code
}

// runJob runs one ticked job. A panic is logged and contained: this runs
// in a goroutine of its own, so it would otherwise take the whole bot down
// — and since the jobs run right at startup, again after every restart.
func runJob(ctx context.Context, logger *slog.Logger, name string, job func(context.Context) error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("job panicked", "job", name, "panic", r, "stack", string(debug.Stack()))
		}
	}()

	if err := job(ctx); err != nil {
		logger.Error("job failed", "job", name, "error", err)
	}
}

// waitFor waits for wg, giving up once ctx is done.
func waitFor(ctx context.Context, wg *sync.WaitGroup) error {
	done := make(chan struct{})

	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// pinger is what /health needs from the database pool.
type pinger interface {
	Ping(ctx context.Context) error
}

// healthHandler reports whether the bot can actually do its job — which it
// can't without the database, however alive the process itself is.
func healthHandler(db pinger, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
		defer cancel()

		if err := db.Ping(ctx); err != nil {
			logger.Error("health check failed", "error", err)
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)

			return
		}

		_, _ = w.Write([]byte("ok"))
	}
}
