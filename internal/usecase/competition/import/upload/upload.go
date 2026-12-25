// Package upload lets the admin import AJP's events page by sending the
// saved file to the bot. It exists because the site's Cloudflare turns the
// server itself away, while a person's own browser gets the page fine. The
// import is the same one cmd/cron/competition_import/ajp runs (see
// import/ajp); this package only gets the page out of Telegram and answers
// with the outcome — always, unlike a nightly run, which stays silent when
// there's nothing new.
package upload

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/ajp"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// maxPageBytes is far above what the page really takes (under 200 KB), and
// far below what would be a burden to hold in memory and parse.
const maxPageBytes = 5 << 20

type UseCase struct {
	bot             sender
	files           files
	importer        importer
	repo            repo
	adminTelegramID int64
}

func New(bot sender, f files, i importer, r repo, adminTelegramID int64) *UseCase {
	return &UseCase{bot: bot, files: f, importer: i, repo: r, adminTelegramID: adminTelegramID}
}

// Handle imports the page the admin has sent as a file. Anything else —
// anybody else's file included — is model.ErrSkip.
func (uc *UseCase) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	if in.Document == nil || u.TelegramID != uc.adminTelegramID {
		return model.ErrSkip
	}

	if !isHTML(in.Document) {
		return uc.bot.Send(ctx, in.ChatID, "Это не HTML-страница.\n\n"+howToText)
	}

	if in.Document.Size > maxPageBytes {
		return uc.bot.Send(ctx, in.ChatID, tooLargeText)
	}

	page, err := uc.files.Download(ctx, in.Document.FileID, maxPageBytes)
	if errors.Is(err, model.ErrFileTooLarge) {
		return uc.bot.Send(ctx, in.ChatID, tooLargeText)
	}
	if err != nil {
		return fmt.Errorf("download page: %w", err)
	}

	report, ok, err := uc.importPage(ctx, string(page))

	var pageErr *ajp.PageError
	if errors.As(err, &pageErr) {
		return uc.bot.Send(ctx, in.ChatID, "Импорт не получился: "+pageErr.Reason+".\n\n"+howToText)
	}
	if err != nil {
		return fmt.Errorf("import page: %w", err)
	}

	if !ok {
		return uc.bot.Send(ctx, in.ChatID, "Сейчас уже идёт другой импорт. Пришли файл ещё раз через минуту.")
	}

	if err := uc.sendSummary(ctx, in, report); err != nil {
		return err
	}

	return uc.importer.NotifyDiffs(ctx, report.Diffs)
}

// importPage runs the import under the lock it shares with the nightly one.
// ok is false when that lock is taken.
func (uc *UseCase) importPage(ctx context.Context, page string) (report *ajp.Report, ok bool, err error) {
	release, ok, err := uc.repo.TryImportLock(ctx)
	if err != nil || !ok {
		return nil, false, err
	}
	defer release()

	report, err = uc.importer.Import(ctx, page, false)
	if err != nil {
		return nil, false, err
	}

	return report, true, nil
}

// sendSummary offers to decide on everything pending, not just on what this
// file has added: if an earlier import broke off halfway or was never
// looked at, its competitions are in the database already, and no later
// import would bring them up as new.
func (uc *UseCase) sendSummary(ctx context.Context, in dto.Input, report *ajp.Report) error {
	pending, err := uc.repo.ListPendingUnauthored(ctx)
	if err != nil {
		return fmt.Errorf("list pending unauthored competitions: %w", err)
	}

	text := summaryText(in.Document.Name, report, len(pending))

	if len(pending) == 0 {
		return uc.bot.Send(ctx, in.ChatID, text)
	}

	return uc.bot.SendWithKeyboard(ctx, in.ChatID, text, ajp.PendingKeyboard())
}

func isHTML(d *dto.Document) bool {
	switch strings.ToLower(filepath.Ext(d.Name)) {
	case ".html", ".htm":
		return true
	default:
		return d.MIMEType == "text/html"
	}
}
