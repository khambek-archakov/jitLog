//go:build integration

package schedule_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/repository/internal/testdb"
	"github.com/khambek-archakov/jitLog/internal/repository/schedule"
)

func TestCreateSlotFromDraft(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("saves the slot and drops the draft", func(t *testing.T) {
		t.Parallel()

		pool := testdb.New(t)
		repo := schedule.New(pool)
		u := testdb.NewUser(t, pool, 1)

		_, err := repo.CreateDraft(ctx, u.ID)
		require.NoError(t, err)

		created, err := repo.CreateSlotFromDraft(ctx, u.ID, 3, 19*60, model.TrainingTypeGi)
		require.NoError(t, err)
		assert.EqualValues(t, 19*60, created.TimeMinutes)

		_, err = repo.GetDraftByUserID(ctx, u.ID)
		assert.ErrorIs(t, err, model.ErrNotFound)
	})

	t.Run("saves nothing if the draft can't be dropped", func(t *testing.T) {
		t.Parallel()

		pool := testdb.New(t)
		repo := schedule.New(pool)
		u := testdb.NewUser(t, pool, 1)

		_, err := repo.CreateDraft(ctx, u.ID)
		require.NoError(t, err)
		testdb.FailDeletes(t, pool, "schedule_draft")

		_, err = repo.CreateSlotFromDraft(ctx, u.ID, 3, 19*60, model.TrainingTypeGi)
		require.Error(t, err)

		slots, err := repo.ListSlots(ctx, u.ID)
		require.NoError(t, err)
		assert.Empty(t, slots)
	})
}

func TestSlot_OnlyOwnerCanChange(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	pool := testdb.New(t)
	repo := schedule.New(pool)
	owner, stranger := testdb.NewUser(t, pool, 1), testdb.NewUser(t, pool, 2)

	created, err := repo.CreateSlot(ctx, owner.ID, 3, 19*60, model.TrainingTypeGi)
	require.NoError(t, err)

	_, err = repo.UpdateSlot(ctx, created.ID, stranger.ID, 1, 60, model.TrainingTypeNoGi, 30)
	require.ErrorIs(t, err, model.ErrNotFound)
	require.NoError(t, repo.DeleteSlot(ctx, created.ID, stranger.ID))

	got, err := repo.GetSlot(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, got)

	updated, err := repo.UpdateSlot(ctx, created.ID, owner.ID, 5, 8*60, model.TrainingTypeNoGi, 75)
	require.NoError(t, err)
	assert.EqualValues(t, 5, updated.DayOfWeek)
	assert.EqualValues(t, 8*60, updated.TimeMinutes)
	assert.Equal(t, model.TrainingTypeNoGi, updated.TrainingType)
	assert.EqualValues(t, 75, updated.DurationMinutes)

	require.NoError(t, repo.DeleteSlot(ctx, created.ID, owner.ID))

	_, err = repo.GetSlot(ctx, created.ID)
	assert.ErrorIs(t, err, model.ErrNotFound)
}
