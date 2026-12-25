//go:generate mockgen -source=$GOFILE -destination=mock_${GOPACKAGE}_test.go -package=${GOPACKAGE}_test
package create

import (
	"context"
	"time"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

type sender interface {
	Send(ctx context.Context, chatID int64, text string) error
	SendWithKeyboard(ctx context.Context, chatID int64, text string, keyboard dto.Keyboard) error
	EditMessageWithKeyboard(ctx context.Context, chatID int64, messageID int, text string, keyboard dto.Keyboard) error
	AnswerCallback(ctx context.Context, callbackID string) error
	AnswerCallbackWithText(ctx context.Context, callbackID, text string) error
}

type draftRepo interface {
	CreateDraft(ctx context.Context, userID int64) (*model.TrainingDraft, error)
	UpdateDraft(ctx context.Context, d *model.TrainingDraft) error
	CreateTrainingFromDraft(
		ctx context.Context,
		userID int64,
		date time.Time,
		trainingType model.TrainingType,
		durationMinutes int32,
	) (*model.Training, error)
	// CountTrainings backs the milestone congratulation in
	// steps.DurationStep.finish — see info.ConfirmationText.
	CountTrainings(ctx context.Context, userID int64) (int, error)
	DeleteDraft(ctx context.Context, userID int64) error
}

// handler mirrors steps' own (also private) step-handler contract — UseCase
// is the only thing that needs to name this type, to keep its dispatch map.
type handler interface {
	Handle(ctx context.Context, u *model.User, d *model.TrainingDraft, in dto.Input) error
}
