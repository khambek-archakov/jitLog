// Command ajp runs one AJP competition import (see
// internal/usecase/competition/import/ajp) and exits — it holds no
// business logic of its own, only wiring: load config, acquire the
// cross-process advisory lock, build the usecase's dependencies, call it
// once, report the outcome. Scheduling is systemd's job (see
// deploy/systemd), not this binary's.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/joho/godotenv"

	"github.com/khambek-archakov/jitLog/internal/configure"
	tgbotapigateway "github.com/khambek-archakov/jitLog/internal/gateway/tgbotapi"
	competitionrepo "github.com/khambek-archakov/jitLog/internal/repository/competition"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/ajp"
)

const (
	success = 0
	fail    = 1
)

const requestTimeout = 15 * time.Second

// telegramTimeout bounds every request to Telegram — see
// tgbotapigateway.NewHTTPClient.
const telegramTimeout = 45 * time.Second

func main() {
	os.Exit(run())
}

func run() int {
	_ = godotenv.Load()

	dryRun := flag.Bool("dry-run", false, "parse and compare only, write nothing and send no Telegram messages")
	fromFile := flag.String(
		"from-file", "", "read a previously saved copy of the page instead of fetching it live (see deploy/systemd/README.md)",
	)
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	token := os.Getenv("TELEGRAM_TOKEN")
	if token == "" {
		logger.Error("TELEGRAM_TOKEN is not set")
		return fail
	}

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		logger.Error("DATABASE_URL is not set")
		return fail
	}

	adminTelegramIDRaw := os.Getenv("ADMIN_TELEGRAM_ID")
	if adminTelegramIDRaw == "" {
		logger.Error("ADMIN_TELEGRAM_ID is not set")
		return fail
	}

	adminTelegramID, err := strconv.ParseInt(adminTelegramIDRaw, 10, 64)
	if err != nil {
		logger.Error("ADMIN_TELEGRAM_ID is not a valid integer", "error", err)
		return fail
	}

	cityDict := ajp.DefaultCityDictionary()

	if path := os.Getenv("AJP_CITY_DICTIONARY_PATH"); path != "" {
		cityDict, err = ajp.LoadCityDictionary(path)
		if err != nil {
			logger.Error("failed to load city dictionary", "path", path, "error", err)
			return fail
		}
	}

	countries := configure.AJPCountries()

	ctx := context.Background()

	db, err := configure.InitDB(ctx, databaseURL)
	if err != nil {
		logger.Error("failed to configure postgres", "error", err)
		return fail
	}
	defer db.Close()

	competitions := competitionrepo.New(db)

	release, locked, err := competitions.TryImportLock(ctx)
	if err != nil {
		logger.Error("failed to acquire the import lock", "error", err)
		return fail
	}

	if !locked {
		logger.Info("another AJP import run is already in progress, exiting")
		return success
	}
	defer release()

	bot, err := tgbotapi.NewBotAPIWithClient(token, tgbotapi.APIEndpoint, tgbotapigateway.NewHTTPClient(telegramTimeout))
	if err != nil {
		logger.Error("failed to init telegram bot", "error", err)
		return fail
	}

	gateway := tgbotapigateway.New(bot, logger)

	var importer *ajp.UseCase

	if *fromFile != "" {
		// A human already solved whatever bot-check the live site might
		// show by saving this copy in their own browser — QuietFailureSender
		// just keeps the one monitoring-failure message from also hitting
		// Telegram, since that same person is watching this terminal.
		importer = ajp.New(ajp.QuietFailureSender(gateway), competitions, ajp.NewFilePageLoader(*fromFile),
			adminTelegramID, countries, cityDict)
		importer.SetSourceLabel("файл " + filepath.Base(*fromFile))
	} else {
		importer = ajp.New(gateway, competitions, ajp.NewHTTPPageLoader(requestTimeout), adminTelegramID, countries, cityDict)
	}

	report, err := importer.Run(ctx, *dryRun)
	if err != nil {
		logger.Error("ajp import failed", "error", err)
		return fail
	}

	logger.Info("ajp import finished", "report", ajp.FormatReport(report))

	if *dryRun {
		fmt.Println(ajp.FormatReport(report))
	}

	return success
}
