//go:build integration

package training_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/repository/internal/testdb"
	"github.com/khambek-archakov/jitLog/internal/repository/training"
)

var date = time.Date(2026, time.March, 15, 0, 0, 0, 0, time.UTC)

func TestCreateTrainingFromDraft(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("saves the training and drops the draft", func(t *testing.T) {
		t.Parallel()

		pool := testdb.New(t)
		repo := training.New(pool)
		u := testdb.NewUser(t, pool, 1)

		_, err := repo.CreateDraft(ctx, u.ID)
		require.NoError(t, err)

		created, err := repo.CreateTrainingFromDraft(ctx, u.ID, date, model.TrainingTypeGi, 90)
		require.NoError(t, err)
		assert.Equal(t, u.ID, created.UserID)
		assert.EqualValues(t, 90, created.DurationMinutes)

		_, err = repo.GetDraftByUserID(ctx, u.ID)
		assert.ErrorIs(t, err, model.ErrNotFound)
	})

	t.Run("saves nothing if the draft can't be dropped", func(t *testing.T) {
		t.Parallel()

		pool := testdb.New(t)
		repo := training.New(pool)
		u := testdb.NewUser(t, pool, 1)

		_, err := repo.CreateDraft(ctx, u.ID)
		require.NoError(t, err)
		testdb.FailDeletes(t, pool, "training_draft")

		_, err = repo.CreateTrainingFromDraft(ctx, u.ID, date, model.TrainingTypeGi, 90)
		require.Error(t, err)

		n, err := repo.CountTrainings(ctx, u.ID)
		require.NoError(t, err)
		assert.Zero(t, n)
	})
}

func TestTraining_OnlyOwnerCanChange(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	pool := testdb.New(t)
	repo := training.New(pool)
	owner, stranger := testdb.NewUser(t, pool, 1), testdb.NewUser(t, pool, 2)

	created, err := repo.CreateTraining(ctx, owner.ID, date, model.TrainingTypeGi, 60, nil)
	require.NoError(t, err)

	_, err = repo.UpdateTraining(ctx, created.ID, stranger.ID, date, model.TrainingTypeNoGi, 1, nil, nil)
	require.ErrorIs(t, err, model.ErrNotFound)
	require.NoError(t, repo.DeleteTraining(ctx, created.ID, stranger.ID))

	got, err := repo.GetTraining(ctx, created.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 60, got.DurationMinutes)

	rounds, notes := int16(5), "note"

	updated, err := repo.UpdateTraining(ctx, created.ID, owner.ID, date, model.TrainingTypeNoGi, 45, &rounds, &notes)
	require.NoError(t, err)
	assert.EqualValues(t, 45, updated.DurationMinutes)
	assert.Equal(t, model.TrainingTypeNoGi, updated.TrainingType)
	assert.Equal(t, &rounds, updated.Rounds)
	assert.Equal(t, &notes, updated.Notes)

	require.NoError(t, repo.DeleteTraining(ctx, created.ID, owner.ID))

	_, err = repo.GetTraining(ctx, created.ID)
	assert.ErrorIs(t, err, model.ErrNotFound)
}
