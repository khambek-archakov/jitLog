package training

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/repository/tx"
)

type Repository struct {
	db *pgxpool.Pool
}

func New(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

func (r *Repository) GetDraftByUserID(ctx context.Context, userID int64) (*model.TrainingDraft, error) {
	const query = `
		select id, user_id, step, training_date, training_type, duration_minutes, created_at, updated_at
		from training_draft
		where user_id = $1
	`

	d, err := scanDraft(r.db.QueryRow(ctx, query, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get training draft by user id: %w", err)
	}

	return d, nil
}

func (r *Repository) CreateDraft(ctx context.Context, userID int64) (*model.TrainingDraft, error) {
	const query = `
		insert into training_draft (user_id)
		values ($1)
		returning id, user_id, step, training_date, training_type, duration_minutes, created_at, updated_at
	`

	d, err := scanDraft(r.db.QueryRow(ctx, query, userID))
	if err != nil {
		return nil, fmt.Errorf("create training draft: %w", err)
	}

	return d, nil
}

func (r *Repository) UpdateDraft(ctx context.Context, d *model.TrainingDraft) error {
	const query = `
		update training_draft
		set step = $2, training_date = $3, training_type = $4, duration_minutes = $5, updated_at = now()
		where id = $1
	`

	_, err := r.db.Exec(ctx, query,
		d.ID, draftStepToDB(d.Step), d.Date, trainingTypeToDB(d.TrainingType), d.DurationMinutes,
	)
	if err != nil {
		return fmt.Errorf("update training draft: %w", err)
	}

	return nil
}

func (r *Repository) DeleteDraft(ctx context.Context, userID int64) error {
	const query = `delete from training_draft where user_id = $1`

	_, err := tx.QuerierFromContext(ctx, r.db).Exec(ctx, query, userID)
	if err != nil {
		return fmt.Errorf("delete training draft: %w", err)
	}

	return nil
}

func (r *Repository) CreateTraining(
	ctx context.Context,
	userID int64,
	date time.Time,
	trainingType model.TrainingType,
	durationMinutes int32,
	notes *string,
) (*model.Training, error) {
	const query = `
		insert into training (user_id, training_date, training_type, duration_minutes, notes)
		values ($1, $2, $3, $4, $5)
		returning id, user_id, training_date, training_type, duration_minutes, rounds, notes, created_at
	`

	t, err := scanTraining(
		tx.QuerierFromContext(ctx, r.db).
			QueryRow(ctx, query, userID, date, trainingTypeToDB(trainingType), durationMinutes, notes),
	)
	if err != nil {
		return nil, fmt.Errorf("create training: %w", err)
	}

	return t, nil
}

// CreateTrainingFromDraft is the create wizard's last step: it inserts the
// training and drops the user's draft in one transaction. Done separately,
// a failure in between would leave the draft behind, and the user's next
// tap would log the same training again.
func (r *Repository) CreateTrainingFromDraft(
	ctx context.Context,
	userID int64,
	date time.Time,
	trainingType model.TrainingType,
	durationMinutes int32,
) (*model.Training, error) {
	var t *model.Training

	err := tx.WithTx(ctx, r.db, func(ctx context.Context) error {
		var err error

		t, err = r.CreateTraining(ctx, userID, date, trainingType, durationMinutes, nil)
		if err != nil {
			return err
		}

		return r.DeleteDraft(ctx, userID)
	})
	if err != nil {
		return nil, err
	}

	return t, nil
}

func (r *Repository) GetTraining(ctx context.Context, id int64) (*model.Training, error) {
	const query = `
		select id, user_id, training_date, training_type, duration_minutes, rounds, notes, created_at
		from training
		where id = $1
	`

	t, err := scanTraining(r.db.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get training by id: %w", err)
	}

	return t, nil
}

// ListTrainings returns up to limit trainings for userID, newest first,
// starting at offset, plus whether more trainings exist past this page.
func (r *Repository) ListTrainings(ctx context.Context, userID int64, limit, offset int) ([]*model.Training, bool, error) {
	const query = `
		select id, user_id, training_date, training_type, duration_minutes, rounds, notes, created_at
		from training
		where user_id = $1
		order by training_date desc, id desc
		limit $2 offset $3
	`

	rows, err := r.db.Query(ctx, query, userID, limit+1, offset)
	if err != nil {
		return nil, false, fmt.Errorf("list trainings: %w", err)
	}
	defer rows.Close()

	var trainings []*model.Training

	for rows.Next() {
		t, err := scanTraining(rows)
		if err != nil {
			return nil, false, fmt.Errorf("scan training: %w", err)
		}

		trainings = append(trainings, t)
	}

	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("list trainings: %w", err)
	}

	hasMore := len(trainings) > limit
	if hasMore {
		trainings = trainings[:limit]
	}

	return trainings, hasMore, nil
}

// ListAllTrainings returns every training for userID, oldest first — for
// stats, which needs the full history (period aggregates and the streak)
// rather than a page of it.
func (r *Repository) ListAllTrainings(ctx context.Context, userID int64) ([]*model.Training, error) {
	const query = `
		select id, user_id, training_date, training_type, duration_minutes, rounds, notes, created_at
		from training
		where user_id = $1
		order by training_date asc, id asc
	`

	rows, err := r.db.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("list all trainings: %w", err)
	}
	defer rows.Close()

	var trainings []*model.Training

	for rows.Next() {
		t, err := scanTraining(rows)
		if err != nil {
			return nil, fmt.Errorf("scan training: %w", err)
		}

		trainings = append(trainings, t)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list all trainings: %w", err)
	}

	return trainings, nil
}

// ListTrainingsBetween returns every training for userID with a date in
// [from, to) — internal/usecase/profile's own belt-promotion
// congratulation, which needs the actual rows (count + total duration)
// for the previous belt's own date range, not just whether any exist.
func (r *Repository) ListTrainingsBetween(ctx context.Context, userID int64, from, to time.Time) ([]*model.Training, error) {
	const query = `
		select id, user_id, training_date, training_type, duration_minutes, rounds, notes, created_at
		from training
		where user_id = $1 and training_date >= $2 and training_date < $3
	`

	rows, err := r.db.Query(ctx, query, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("list trainings between: %w", err)
	}
	defer rows.Close()

	var trainings []*model.Training

	for rows.Next() {
		t, err := scanTraining(rows)
		if err != nil {
			return nil, fmt.Errorf("scan training: %w", err)
		}

		trainings = append(trainings, t)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list trainings between: %w", err)
	}

	return trainings, nil
}

// HasTrainingBetween reports whether userID has any training logged with a
// date in [from, to] inclusive — the reminder job's own "already trained
// this week" check.
func (r *Repository) HasTrainingBetween(ctx context.Context, userID int64, from, to time.Time) (bool, error) {
	const query = `
		select exists(
			select 1 from training where user_id = $1 and training_date >= $2 and training_date <= $3
		)
	`

	var exists bool

	if err := r.db.QueryRow(ctx, query, userID, from, to).Scan(&exists); err != nil {
		return false, fmt.Errorf("check training between: %w", err)
	}

	return exists, nil
}

// CountTrainings counts every training ever logged for userID — the
// milestone congratulation's own "which number training is this" check
// (see internal/usecase/training/info.ConfirmationText).
func (r *Repository) CountTrainings(ctx context.Context, userID int64) (int, error) {
	const query = `select count(*) from training where user_id = $1`

	var n int

	if err := r.db.QueryRow(ctx, query, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count trainings: %w", err)
	}

	return n, nil
}

// CountTrainingsOnDate counts userID's trainings logged with date exactly
// equal to date — the post-session reminder's own "fewer trainings logged
// today than scheduled slots so far" check (see
// internal/usecase/reminder), and the rec: callback's own repeat-tap
// guard, which runs the identical comparison.
func (r *Repository) CountTrainingsOnDate(ctx context.Context, userID int64, date time.Time) (int, error) {
	const query = `select count(*) from training where user_id = $1 and training_date = $2`

	var n int

	if err := r.db.QueryRow(ctx, query, userID, date).Scan(&n); err != nil {
		return 0, fmt.Errorf("count trainings on date: %w", err)
	}

	return n, nil
}

// LatestTrainingOnDate returns the most recently created training for
// userID with date exactly equal to date, if any — the post-session
// reminder's rec: callback uses this to show "already recorded" on a
// repeat tap instead of creating a duplicate.
func (r *Repository) LatestTrainingOnDate(ctx context.Context, userID int64, date time.Time) (*model.Training, error) {
	const query = `
		select id, user_id, training_date, training_type, duration_minutes, rounds, notes, created_at
		from training
		where user_id = $1 and training_date = $2
		order by id desc
		limit 1
	`

	t, err := scanTraining(r.db.QueryRow(ctx, query, userID, date))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get latest training on date: %w", err)
	}

	return t, nil
}

// UpdateTraining only ever touches userID's own training — anyone else's id
// is model.ErrNotFound.
func (r *Repository) UpdateTraining(
	ctx context.Context,
	id, userID int64,
	date time.Time,
	trainingType model.TrainingType,
	durationMinutes int32,
	rounds *int16,
	notes *string,
) (*model.Training, error) {
	const query = `
		update training
		set training_date = $3, training_type = $4, duration_minutes = $5, rounds = $6, notes = $7
		where id = $1 and user_id = $2
		returning id, user_id, training_date, training_type, duration_minutes, rounds, notes, created_at
	`

	t, err := scanTraining(
		r.db.QueryRow(ctx, query, id, userID, date, trainingTypeToDB(trainingType), durationMinutes, rounds, notes),
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update training: %w", err)
	}

	return t, nil
}

func (r *Repository) DeleteTraining(ctx context.Context, id, userID int64) error {
	const query = `delete from training where id = $1 and user_id = $2`

	_, err := r.db.Exec(ctx, query, id, userID)
	if err != nil {
		return fmt.Errorf("delete training: %w", err)
	}

	return nil
}

func (r *Repository) GetEditDraftByUserID(ctx context.Context, userID int64) (*model.TrainingEditDraft, error) {
	const query = `
		select user_id, training_id, field, created_at
		from training_edit_draft
		where user_id = $1
	`

	d, err := scanEditDraft(r.db.QueryRow(ctx, query, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get training edit draft by user id: %w", err)
	}

	return d, nil
}

func (r *Repository) SetEditDraft(ctx context.Context, userID, trainingID int64, field model.TrainingEditField) error {
	const query = `
		insert into training_edit_draft (user_id, training_id, field)
		values ($1, $2, $3)
		on conflict (user_id) do update set training_id = $2, field = $3, created_at = now()
	`

	_, err := r.db.Exec(ctx, query, userID, trainingID, editFieldToDB(field))
	if err != nil {
		return fmt.Errorf("set training edit draft: %w", err)
	}

	return nil
}

func (r *Repository) DeleteEditDraft(ctx context.Context, userID int64) error {
	const query = `delete from training_edit_draft where user_id = $1`

	_, err := r.db.Exec(ctx, query, userID)
	if err != nil {
		return fmt.Errorf("delete training edit draft: %w", err)
	}

	return nil
}

func scanEditDraft(row pgx.Row) (*model.TrainingEditDraft, error) {
	var (
		d     model.TrainingEditDraft
		field int16
	)

	err := row.Scan(&d.UserID, &d.TrainingID, &field, &d.CreatedAt)
	if err != nil {
		return nil, err
	}

	d.Field = editFieldFromDB(field)

	return &d, nil
}

func scanDraft(row pgx.Row) (*model.TrainingDraft, error) {
	var (
		d            model.TrainingDraft
		step         int16
		trainingType int16
	)

	err := row.Scan(
		&d.ID,
		&d.UserID,
		&step,
		&d.Date,
		&trainingType,
		&d.DurationMinutes,
		&d.CreatedAt,
		&d.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	d.Step = draftStepFromDB(step)
	d.TrainingType = trainingTypeFromDB(trainingType)

	return &d, nil
}

func scanTraining(row pgx.Row) (*model.Training, error) {
	var (
		t            model.Training
		trainingType int16
	)

	err := row.Scan(
		&t.ID,
		&t.UserID,
		&t.Date,
		&trainingType,
		&t.DurationMinutes,
		&t.Rounds,
		&t.Notes,
		&t.CreatedAt,
	)
	if err != nil {
		return nil, err
	}

	t.TrainingType = trainingTypeFromDB(trainingType)

	return &t, nil
}
