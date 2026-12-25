//go:build integration

package user_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/repository/internal/testdb"
	"github.com/khambek-archakov/jitLog/internal/repository/user"
)

func TestChangeBelt(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	pool := testdb.New(t)
	repo := user.New(pool)
	u := testdb.NewUser(t, pool, 1)

	first := time.Date(2024, time.May, 1, 0, 0, 0, 0, time.UTC)
	again := time.Date(2026, time.May, 1, 0, 0, 0, 0, time.UTC)

	belt := func() model.Belt {
		got, err := repo.GetByID(ctx, u.ID)
		require.NoError(t, err)

		return got.Belt
	}

	recorded, err := repo.ChangeBelt(ctx, u.ID, model.BeltBlue, first, true)
	require.NoError(t, err)
	assert.True(t, recorded)
	assert.Equal(t, model.BeltBlue, belt())

	// A mistaken tap down...
	recorded, err = repo.ChangeBelt(ctx, u.ID, model.BeltWhite, again, false)
	require.NoError(t, err)
	assert.False(t, recorded)
	assert.Equal(t, model.BeltWhite, belt())

	// ...and back up: the belt changes, the original promotion date stays.
	recorded, err = repo.ChangeBelt(ctx, u.ID, model.BeltBlue, again, true)
	require.NoError(t, err)
	assert.False(t, recorded)
	assert.Equal(t, model.BeltBlue, belt())

	promotions, err := repo.ListBeltPromotions(ctx, u.ID)
	require.NoError(t, err)
	require.Len(t, promotions, 1)
	assert.Equal(t, first, promotions[0].PromotedAt.UTC())
}
