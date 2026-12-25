// Package submit owns "📤 Предложить в каталог" — turning a personal
// tournament entry (which must already have a URL) into a shared catalog
// one, via a three-step dedup chain: an exact source-URL match attaches
// silently, a date±2-days/same-city candidate lets the submitter confirm
// it by hand, and only when neither applies does a brand new pending
// catalog entry get created and sent to the admin for moderation (see
// sibling package competition/moderate).
package submit

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

const (
	notFoundText = "Соревнование не найдено."
	needsURLText = "Нужна ссылка, чтобы предложить соревнование в каталог."

	alreadyLinkedText = "Это соревнование уже отправлено в каталог."
	rejectedText      = "Это соревнование уже проверяли и в каталог не взяли. В твоём списке оно остаётся."
	noCandidateText   = "Этого соревнования больше нет в каталоге."
)

// callbackSubmitPrefix is followed by "{id}" (the initial tap),
// "{id}:attach:{candidateID}" (picking a candidate) or "{id}:new"
// (declining every candidate).
const callbackSubmitPrefix = "competition:submit:"

type UseCase struct {
	bot         sender
	repo        repo
	adminChatID int64
}

func New(bot sender, r repo, adminChatID int64) *UseCase {
	return &UseCase{bot: bot, repo: r, adminChatID: adminChatID}
}

// Handle dispatches every competition:submit:* callback — Router only
// reaches this usecase for that prefix.
func (uc *UseCase) Handle(ctx context.Context, u *model.User, in dto.Input) error {
	if !in.HasCallback {
		return nil
	}

	rest := strings.TrimPrefix(in.CallbackData, callbackSubmitPrefix)

	idStr, action, _ := strings.Cut(rest, ":")

	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return uc.bot.AnswerCallback(ctx, in.CallbackID)
	}

	c, err := uc.repo.GetUserCompetition(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return uc.bot.AnswerCallbackWithText(ctx, in.CallbackID, notFoundText)
	}
	if err != nil {
		return fmt.Errorf("get user competition: %w", err)
	}

	if c.UserID != u.ID {
		return uc.bot.AnswerCallbackWithText(ctx, in.CallbackID, notFoundText)
	}

	if c.URL == nil || *c.URL == "" {
		return uc.bot.AnswerCallbackWithText(ctx, in.CallbackID, needsURLText)
	}

	// Set by the very first successful tap, so a repeat one (the buttons
	// stay in the chat) must not submit the same record twice.
	if c.CompetitionID != nil {
		return uc.bot.AnswerCallbackWithText(ctx, in.CallbackID, alreadyLinkedText)
	}

	switch {
	case action == "":
		return uc.begin(ctx, u, c, in)

	case action == "new":
		return uc.createNew(ctx, u, c, in)

	case strings.HasPrefix(action, "attach:"):
		candidateID, err := strconv.ParseInt(strings.TrimPrefix(action, "attach:"), 10, 64)
		if err != nil {
			return uc.bot.AnswerCallback(ctx, in.CallbackID)
		}

		return uc.attach(ctx, c, in, candidateID)

	default:
		return uc.bot.AnswerCallback(ctx, in.CallbackID)
	}
}

// begin runs the dedup chain: exact URL match, then a date/city candidate
// search (only possible if the record has a city at all), then falls
// through to creating a brand new catalog entry.
func (uc *UseCase) begin(ctx context.Context, u *model.User, c *model.UserCompetition, in dto.Input) error {
	source, err := uc.repo.FindSourceByURL(ctx, *c.URL)
	if err == nil {
		return uc.linkToKnown(ctx, c, in, source.CompetitionID)
	}
	if !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("find competition source by url: %w", err)
	}

	if c.City != nil && *c.City != "" {
		candidates, err := uc.repo.FindCandidates(ctx, c.Date, *c.City)
		if err != nil {
			return fmt.Errorf("find candidate competitions: %w", err)
		}

		if len(candidates) > 0 {
			if err := uc.bot.AnswerCallback(ctx, in.CallbackID); err != nil {
				return err
			}

			return uc.bot.SendWithKeyboard(ctx, in.ChatID, "Это один из них?", candidateKeyboard(c.ID, candidates))
		}
	}

	return uc.createNew(ctx, u, c, in)
}

// linkToKnown handles a URL the catalog has already seen: the record is
// attached to that entry, unless the admin rejected it — then the user is
// told so, and nothing is linked.
func (uc *UseCase) linkToKnown(ctx context.Context, c *model.UserCompetition, in dto.Input, competitionID int64) error {
	known, err := uc.repo.GetCompetition(ctx, competitionID)
	if err != nil {
		return fmt.Errorf("get competition: %w", err)
	}

	if known.Status == model.CompetitionStatusRejected {
		if err := uc.bot.AnswerCallback(ctx, in.CallbackID); err != nil {
			return err
		}

		return uc.bot.Send(ctx, in.ChatID, rejectedText)
	}

	if err := uc.repo.LinkUserCompetition(ctx, c.ID, known.ID); err != nil {
		return fmt.Errorf("link user competition: %w", err)
	}

	if err := uc.bot.AnswerCallback(ctx, in.CallbackID); err != nil {
		return err
	}

	return uc.bot.Send(ctx, in.ChatID, "Такое соревнование уже есть в каталоге — привязал твою запись к нему.")
}

func (uc *UseCase) attach(ctx context.Context, c *model.UserCompetition, in dto.Input, candidateID int64) error {
	candidate, err := uc.repo.GetCompetition(ctx, candidateID)
	if errors.Is(err, model.ErrNotFound) {
		return uc.bot.AnswerCallbackWithText(ctx, in.CallbackID, noCandidateText)
	}
	if err != nil {
		return fmt.Errorf("get competition: %w", err)
	}

	// The candidate list may be old: the admin could have rejected it since.
	if candidate.Status == model.CompetitionStatusRejected {
		return uc.bot.AnswerCallbackWithText(ctx, in.CallbackID, noCandidateText)
	}

	if err := uc.repo.AttachUserCompetition(ctx, c.ID, candidate.ID, *c.URL); err != nil {
		return fmt.Errorf("attach user competition: %w", err)
	}

	if err := uc.bot.AnswerCallback(ctx, in.CallbackID); err != nil {
		return err
	}

	return uc.bot.Send(ctx, in.ChatID, "Привязал к существующему соревнованию в каталоге.")
}

func (uc *UseCase) createNew(ctx context.Context, u *model.User, c *model.UserCompetition, in dto.Input) error {
	created, err := uc.repo.SubmitCompetition(ctx, c, u.ID)
	if errors.Is(err, model.ErrDuplicateSource) {
		// Someone else submitted the same link while this user was looking
		// at the candidate list.
		source, err := uc.repo.FindSourceByURL(ctx, *c.URL)
		if err != nil {
			return fmt.Errorf("find competition source by url: %w", err)
		}

		return uc.linkToKnown(ctx, c, in, source.CompetitionID)
	}
	if err != nil {
		return fmt.Errorf("submit competition: %w", err)
	}

	if err := uc.bot.AnswerCallback(ctx, in.CallbackID); err != nil {
		return err
	}

	if err := uc.bot.Send(ctx, in.ChatID, "Отправил соревнование на модерацию — админ скоро проверит."); err != nil {
		return err
	}

	return uc.bot.SendWithKeyboard(ctx, uc.adminChatID, moderationText(created, *c.URL), moderationKeyboard(created.ID))
}
