package chain

import (
	"context"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// uploadTrigger covers a file sent to the bot. Whose file counts is up to
// competitionUpload: for anybody else's it returns model.ErrSkip, and the
// message goes on down the chain like any other.
type uploadTrigger struct {
	upload competitionUpload
}

func (h *uploadTrigger) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	if in.Document == nil {
		return model.ErrSkip
	}

	return h.upload.Handle(ctx, u, in)
}
