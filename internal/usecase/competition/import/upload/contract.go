//go:generate mockgen -source=$GOFILE -destination=mock_${GOPACKAGE}_test.go -package=${GOPACKAGE}_test
package upload

import (
	"context"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/competition/import/ajp"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

type sender interface {
	Send(ctx context.Context, chatID int64, text string) error
	SendWithKeyboard(ctx context.Context, chatID int64, text string, keyboard dto.Keyboard) error
}

type files interface {
	// Download returns model.ErrFileTooLarge for a file over maxBytes.
	Download(ctx context.Context, fileID string, maxBytes int64) ([]byte, error)
}

type importer interface {
	// Import returns *ajp.PageError if there's nothing on the page to
	// import from.
	Import(ctx context.Context, page string, dryRun bool) (*ajp.Report, error)
	NotifyDiffs(ctx context.Context, diffs []ajp.DiffNotice) error
}

type repo interface {
	// TryImportLock keeps two imports from running at once. ok is false
	// when another one already is.
	TryImportLock(ctx context.Context) (release func(), ok bool, err error)
	ListPendingUnauthored(ctx context.Context) ([]*model.Competition, error)
}
