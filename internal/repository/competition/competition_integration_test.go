//go:build integration

package competition_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/repository/competition"
	"github.com/khambek-archakov/jitLog/internal/repository/internal/testdb"
)

const url = "https://example.com/moscow-open"

var (
	ctx  = context.Background()
	date = time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC)
)

// personal creates a record in userID's own list, the way a user ends up
// with one before submitting it: created first, its link added later.
func personal(t *testing.T, repo *competition.Repository, userID int64, title, url string) *model.UserCompetition {
	t.Helper()

	c, err := repo.CreateUserCompetition(ctx, userID, title, date)
	require.NoError(t, err)

	c, err = repo.UpdateUserCompetition(ctx, c.ID, userID, title, date, nil, nil, &url, nil)
	require.NoError(t, err)

	return c
}

// linkedTo reads which catalog entry a personal record points at.
func linkedTo(t *testing.T, repo *competition.Repository, id int64) *int64 {
	t.Helper()

	c, err := repo.GetUserCompetition(ctx, id)
	require.NoError(t, err)

	return c.CompetitionID
}

func TestCreateUserCompetitionFromDraft(t *testing.T) {
	t.Parallel()

	t.Run("saves the record and drops the draft", func(t *testing.T) {
		t.Parallel()

		pool := testdb.New(t)
		repo := competition.New(pool)
		u := testdb.NewUser(t, pool, 1)

		_, err := repo.CreateDraft(ctx, u.ID, false)
		require.NoError(t, err)

		created, err := repo.CreateUserCompetitionFromDraft(ctx, u.ID, "Moscow Open", date)
		require.NoError(t, err)
		assert.Equal(t, "Moscow Open", created.Title)

		_, err = repo.GetDraftByUserID(ctx, u.ID)
		assert.ErrorIs(t, err, model.ErrNotFound)
	})

	t.Run("saves nothing if the draft can't be dropped", func(t *testing.T) {
		t.Parallel()

		pool := testdb.New(t)
		repo := competition.New(pool)
		u := testdb.NewUser(t, pool, 1)

		_, err := repo.CreateDraft(ctx, u.ID, false)
		require.NoError(t, err)
		testdb.FailDeletes(t, pool, "user_competition_draft")

		_, err = repo.CreateUserCompetitionFromDraft(ctx, u.ID, "Moscow Open", date)
		require.Error(t, err)

		upcoming, err := repo.ListUpcoming(ctx, u.ID, date)
		require.NoError(t, err)
		assert.Empty(t, upcoming)
	})
}

func TestUserCompetition_OnlyOwnerCanChange(t *testing.T) {
	t.Parallel()

	pool := testdb.New(t)
	repo := competition.New(pool)
	owner, stranger := testdb.NewUser(t, pool, 1), testdb.NewUser(t, pool, 2)

	created := personal(t, repo, owner.ID, "Moscow Open", url)

	_, err := repo.UpdateUserCompetition(ctx, created.ID, stranger.ID, "Hacked", date, nil, nil, nil, nil)
	require.ErrorIs(t, err, model.ErrNotFound)
	require.NoError(t, repo.DeleteUserCompetition(ctx, created.ID, stranger.ID))

	got, err := repo.GetUserCompetition(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "Moscow Open", got.Title)

	require.NoError(t, repo.DeleteUserCompetition(ctx, created.ID, owner.ID))

	_, err = repo.GetUserCompetition(ctx, created.ID)
	assert.ErrorIs(t, err, model.ErrNotFound)
}

func TestSubmitCompetition(t *testing.T) {
	t.Parallel()

	pool := testdb.New(t)
	repo := competition.New(pool)
	first, second := testdb.NewUser(t, pool, 1), testdb.NewUser(t, pool, 2)

	mine := personal(t, repo, first.ID, "Moscow Open", url)

	submitted, err := repo.SubmitCompetition(ctx, mine, first.ID)
	require.NoError(t, err)
	assert.Equal(t, model.CompetitionStatusPending, submitted.Status)
	assert.Equal(t, &submitted.ID, linkedTo(t, repo, mine.ID))

	source, err := repo.FindSourceByURL(ctx, url)
	require.NoError(t, err)
	assert.Equal(t, submitted.ID, source.CompetitionID)
	assert.True(t, source.IsPrimary)

	// The same link again: refused, and no half-created entry left behind.
	theirs := personal(t, repo, second.ID, "Moscow Open 2026", url)

	_, err = repo.SubmitCompetition(ctx, theirs, second.ID)
	require.ErrorIs(t, err, model.ErrDuplicateSource)
	assert.Nil(t, linkedTo(t, repo, theirs.ID))

	var entries int
	require.NoError(t, pool.QueryRow(ctx, `select count(*) from competition`).Scan(&entries))
	assert.Equal(t, 1, entries)
}

func TestAttachUserCompetition(t *testing.T) {
	t.Parallel()

	pool := testdb.New(t)
	repo := competition.New(pool)
	u := testdb.NewUser(t, pool, 1)

	entry, err := repo.CreateImportedCompetition(ctx, "Moscow Open", date, nil, nil, url+"/official")
	require.NoError(t, err)

	mine := personal(t, repo, u.ID, "Moscow Open", url)

	// Twice: a URL that's already recorded must not make it fail.
	for range 2 {
		require.NoError(t, repo.AttachUserCompetition(ctx, mine.ID, entry.ID, url))
	}

	assert.Equal(t, &entry.ID, linkedTo(t, repo, mine.ID))

	source, err := repo.FindSourceByURL(ctx, url)
	require.NoError(t, err)
	assert.Equal(t, entry.ID, source.CompetitionID)
	assert.False(t, source.IsPrimary)
}

func TestMergeCompetition(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (repo *competition.Repository, mine *model.UserCompetition, pending, existing int64) {
		t.Helper()

		pool := testdb.New(t)
		repo = competition.New(pool)
		u := testdb.NewUser(t, pool, 1)

		mine = personal(t, repo, u.ID, "Moscow Open", url)

		submitted, err := repo.SubmitCompetition(ctx, mine, u.ID)
		require.NoError(t, err)

		target, err := repo.CreateImportedCompetition(ctx, "Moscow Open 2026", date, nil, nil, url+"/2026")
		require.NoError(t, err)

		return repo, mine, submitted.ID, target.ID
	}

	t.Run("a pending entry's owners and links move over", func(t *testing.T) {
		t.Parallel()

		repo, mine, pending, existing := setup(t)

		merged, err := repo.MergeCompetition(ctx, pending, existing)
		require.NoError(t, err)
		assert.True(t, merged)

		assert.Equal(t, &existing, linkedTo(t, repo, mine.ID))

		source, err := repo.FindSourceByURL(ctx, url)
		require.NoError(t, err)
		assert.Equal(t, existing, source.CompetitionID)

		_, err = repo.GetCompetition(ctx, pending)
		require.ErrorIs(t, err, model.ErrNotFound)

		merged, err = repo.MergeCompetition(ctx, pending, existing)
		require.NoError(t, err)
		assert.False(t, merged, "a second tap")
	})

	t.Run("an entry already decided on isn't touched at all", func(t *testing.T) {
		t.Parallel()

		repo, mine, decided, existing := setup(t)

		changed, err := repo.SetCompetitionStatus(ctx, decided, model.CompetitionStatusPublished)
		require.NoError(t, err)
		require.True(t, changed)

		merged, err := repo.MergeCompetition(ctx, decided, existing)
		require.NoError(t, err)
		assert.False(t, merged)

		assert.Equal(t, &decided, linkedTo(t, repo, mine.ID))

		source, err := repo.FindSourceByURL(ctx, url)
		require.NoError(t, err)
		assert.Equal(t, decided, source.CompetitionID)
	})
}

func TestSearchCompetitionsByTitle(t *testing.T) {
	t.Parallel()

	repo := competition.New(testdb.New(t))

	add := func(title string, status model.CompetitionStatus) int64 {
		c, err := repo.CreateImportedCompetition(ctx, title, date, nil, nil, url+"/"+title)
		require.NoError(t, err)

		if status != model.CompetitionStatusPending {
			_, err = repo.SetCompetitionStatus(ctx, c.ID, status)
			require.NoError(t, err)
		}

		return c.ID
	}

	published := add("Moscow Open 100%", model.CompetitionStatusPublished)
	pending := add("Moscow Cup", model.CompetitionStatusPending)
	add("Moscow Rejected", model.CompetitionStatusRejected)
	self := add("Moscow Self", model.CompetitionStatusPending)

	for term, want := range map[string][]int64{
		"moscow": {published, pending},
		"100%":   {published},
		"%":      {published},
		"_":      nil,
		`\`:      nil,
	} {
		found, err := repo.SearchCompetitionsByTitle(ctx, term, self, 10)
		require.NoError(t, err)

		var got []int64
		for _, c := range found {
			got = append(got, c.ID)
		}

		assert.ElementsMatch(t, want, got, "term %q", term)
	}
}

func TestImportDiff(t *testing.T) {
	t.Parallel()

	repo := competition.New(testdb.New(t))
	moved, movedAgain := date.AddDate(0, 0, 1), date.AddDate(0, 0, 2)

	entry, err := repo.CreateImportedCompetition(ctx, "Moscow Open", date, nil, nil, url)
	require.NoError(t, err)

	currentDate := func() time.Time {
		c, err := repo.GetCompetition(ctx, entry.ID)
		require.NoError(t, err)

		return c.Date.UTC()
	}

	// "➡️ Оставить": remembered, and "✏️ Обновить" on the same message no
	// longer applies.
	require.NoError(t, repo.CreateImportDiff(ctx, entry.ID, moved, nil, nil))
	require.NoError(t, repo.DismissImportDiff(ctx, entry.ID))

	diff, err := repo.GetImportDiff(ctx, entry.ID)
	require.NoError(t, err)
	assert.NotNil(t, diff.DismissedAt)

	applied, err := repo.ApplyImportDiff(ctx, entry.ID)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.Equal(t, date, currentDate())

	// A different proposal is a new question, and can be applied.
	require.NoError(t, repo.CreateImportDiff(ctx, entry.ID, movedAgain, nil, nil))

	diff, err = repo.GetImportDiff(ctx, entry.ID)
	require.NoError(t, err)
	assert.Nil(t, diff.DismissedAt)

	applied, err = repo.ApplyImportDiff(ctx, entry.ID)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, movedAgain, currentDate())
}

func TestCreateImportedCompetition(t *testing.T) {
	t.Parallel()

	repo := competition.New(testdb.New(t))

	entry, err := repo.CreateImportedCompetition(ctx, "Moscow Open", date, nil, nil, url)
	require.NoError(t, err)

	source, err := repo.FindSourceByURL(ctx, url)
	require.NoError(t, err)
	assert.Equal(t, entry.ID, source.CompetitionID)
	assert.True(t, source.IsPrimary)

	// The link is taken: the second entry must not stay behind without one.
	_, err = repo.CreateImportedCompetition(ctx, "Moscow Open again", date, nil, nil, url)
	require.ErrorIs(t, err, model.ErrDuplicateSource)

	pending, err := repo.ListPendingUnauthored(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, entry.ID, pending[0].ID)
}

func TestTryImportLock(t *testing.T) {
	t.Parallel()

	repo := competition.New(testdb.New(t))

	release, ok, err := repo.TryImportLock(ctx)
	require.NoError(t, err)
	require.True(t, ok)

	_, ok, err = repo.TryImportLock(ctx)
	require.NoError(t, err)
	assert.False(t, ok, "another import is still running")

	release()

	// Released even if the import's own time has run out by then.
	expiring, cancel := context.WithCancel(ctx)

	release, ok, err = repo.TryImportLock(expiring)
	require.NoError(t, err)
	require.True(t, ok)

	cancel()
	release()

	release, ok, err = repo.TryImportLock(ctx)
	require.NoError(t, err)
	assert.True(t, ok)
	release()
}
