package competition

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/khambek-archakov/jitLog/internal/model"
	"github.com/khambek-archakov/jitLog/internal/repository/tx"
)

// pgUniqueViolation mirrors internal/repository/user's own private
// constant — Postgres's standard SQLSTATE code for a unique violation.
const pgUniqueViolation = "23505"

type Repository struct {
	db *pgxpool.Pool
}

func New(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

func (r *Repository) GetDraftByUserID(ctx context.Context, userID int64) (*model.UserCompetitionDraft, error) {
	const query = `
		select id, user_id, step, title, date, created_at, updated_at
		from user_competition_draft
		where user_id = $1
	`

	d, err := scanDraft(r.db.QueryRow(ctx, query, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get user competition draft by user id: %w", err)
	}

	return d, nil
}

func (r *Repository) CreateDraft(ctx context.Context, userID int64, fromCatalog bool) (*model.UserCompetitionDraft, error) {
	const query = `
		insert into user_competition_draft (user_id, step)
		values ($1, $2)
		returning id, user_id, step, title, date, created_at, updated_at
	`

	step := draftStepToDB(model.UserCompetitionDraftStepAwaitingTitle, fromCatalog)

	d, err := scanDraft(r.db.QueryRow(ctx, query, userID, step))
	if err != nil {
		return nil, fmt.Errorf("create user competition draft: %w", err)
	}

	return d, nil
}

func (r *Repository) UpdateDraft(ctx context.Context, d *model.UserCompetitionDraft) error {
	const query = `
		update user_competition_draft
		set step = $2, title = $3, date = $4, updated_at = now()
		where id = $1
	`

	_, err := r.db.Exec(ctx, query, d.ID, draftStepToDB(d.Step, d.FromCatalog), d.Title, d.Date)
	if err != nil {
		return fmt.Errorf("update user competition draft: %w", err)
	}

	return nil
}

func (r *Repository) DeleteDraft(ctx context.Context, userID int64) error {
	const query = `delete from user_competition_draft where user_id = $1`

	_, err := tx.QuerierFromContext(ctx, r.db).Exec(ctx, query, userID)
	if err != nil {
		return fmt.Errorf("delete user competition draft: %w", err)
	}

	return nil
}

// CreateUserCompetitionFromDraft is the create wizard's last step: it
// inserts the record and drops the user's draft in one transaction — see
// training.CreateTrainingFromDraft for why.
func (r *Repository) CreateUserCompetitionFromDraft(
	ctx context.Context, userID int64, title string, date time.Time,
) (*model.UserCompetition, error) {
	var c *model.UserCompetition

	err := tx.WithTx(ctx, r.db, func(ctx context.Context) error {
		var err error

		c, err = r.CreateUserCompetition(ctx, userID, title, date)
		if err != nil {
			return err
		}

		return r.DeleteDraft(ctx, userID)
	})
	if err != nil {
		return nil, err
	}

	return c, nil
}

func (r *Repository) CreateUserCompetition(
	ctx context.Context, userID int64, title string, date time.Time,
) (*model.UserCompetition, error) {
	const query = `
		insert into user_competition (user_id, title, date)
		values ($1, $2, $3)
		returning id, user_id, competition_id, title, date, end_date, city, url, result, created_at, updated_at
	`

	c, err := scanUserCompetition(tx.QuerierFromContext(ctx, r.db).QueryRow(ctx, query, userID, title, date))
	if err != nil {
		return nil, fmt.Errorf("create user competition: %w", err)
	}

	return c, nil
}

// CreateUserCompetitionFromCatalog is "➕ В мои" — copies a catalog entry's
// fields into a brand new personal record and links it via competitionID,
// so it behaves exactly like any other personal record from then on
// (editable, deletable, submittable again, independent of the catalog
// entry it was copied from).
func (r *Repository) CreateUserCompetitionFromCatalog(
	ctx context.Context, userID, competitionID int64, title string, date time.Time, endDate *time.Time, city, url *string,
) (*model.UserCompetition, error) {
	const query = `
		insert into user_competition (user_id, competition_id, title, date, end_date, city, url)
		values ($1, $2, $3, $4, $5, $6, $7)
		returning id, user_id, competition_id, title, date, end_date, city, url, result, created_at, updated_at
	`

	c, err := scanUserCompetition(r.db.QueryRow(ctx, query, userID, competitionID, title, date, endDate, city, url))
	if err != nil {
		return nil, fmt.Errorf("create user competition from catalog: %w", err)
	}

	return c, nil
}

func (r *Repository) GetUserCompetition(ctx context.Context, id int64) (*model.UserCompetition, error) {
	const query = `
		select id, user_id, competition_id, title, date, end_date, city, url, result, created_at, updated_at
		from user_competition
		where id = $1
	`

	c, err := scanUserCompetition(r.db.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get user competition by id: %w", err)
	}

	return c, nil
}

// ListUpcoming returns every tournament for userID whose COALESCE(end_date,
// date) hasn't passed today yet, soonest first — the main "🏆 Соревнования"
// screen, deliberately unpaginated (unlike ListPast) since an upcoming list
// naturally stays short.
func (r *Repository) ListUpcoming(ctx context.Context, userID int64, today time.Time) ([]*model.UserCompetition, error) {
	const query = `
		select id, user_id, competition_id, title, date, end_date, city, url, result, created_at, updated_at
		from user_competition
		where user_id = $1 and coalesce(end_date, date) >= $2
		order by date asc, id asc
	`

	return r.listUserCompetitions(ctx, query, userID, today)
}

// ListPast returns up to limit tournaments for userID whose COALESCE(end_date,
// date) is before today, newest first, starting at offset, plus whether
// more exist past this page.
func (r *Repository) ListPast(
	ctx context.Context, userID int64, today time.Time, limit, offset int,
) ([]*model.UserCompetition, bool, error) {
	const query = `
		select id, user_id, competition_id, title, date, end_date, city, url, result, created_at, updated_at
		from user_competition
		where user_id = $1 and coalesce(end_date, date) < $2
		order by date desc, id desc
		limit $3 offset $4
	`

	rows, err := r.db.Query(ctx, query, userID, today, limit+1, offset)
	if err != nil {
		return nil, false, fmt.Errorf("list past user competitions: %w", err)
	}
	defer rows.Close()

	competitions, err := scanUserCompetitions(rows)
	if err != nil {
		return nil, false, err
	}

	hasMore := len(competitions) > limit
	if hasMore {
		competitions = competitions[:limit]
	}

	return competitions, hasMore, nil
}

func (r *Repository) listUserCompetitions(
	ctx context.Context, query string, args ...any,
) ([]*model.UserCompetition, error) {
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list user competitions: %w", err)
	}
	defer rows.Close()

	return scanUserCompetitions(rows)
}

// UpdateUserCompetition only ever touches userID's own record — anyone
// else's id is model.ErrNotFound.
func (r *Repository) UpdateUserCompetition(
	ctx context.Context,
	id, userID int64,
	title string,
	date time.Time,
	endDate *time.Time,
	city, url, result *string,
) (*model.UserCompetition, error) {
	const query = `
		update user_competition
		set title = $3, date = $4, end_date = $5, city = $6, url = $7, result = $8, updated_at = now()
		where id = $1 and user_id = $2
		returning id, user_id, competition_id, title, date, end_date, city, url, result, created_at, updated_at
	`

	c, err := scanUserCompetition(r.db.QueryRow(ctx, query, id, userID, title, date, endDate, city, url, result))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update user competition: %w", err)
	}

	return c, nil
}

func (r *Repository) DeleteUserCompetition(ctx context.Context, id, userID int64) error {
	const query = `delete from user_competition where id = $1 and user_id = $2`

	_, err := r.db.Exec(ctx, query, id, userID)
	if err != nil {
		return fmt.Errorf("delete user competition: %w", err)
	}

	return nil
}

func (r *Repository) GetEditDraftByUserID(ctx context.Context, userID int64) (*model.UserCompetitionEditDraft, error) {
	const query = `
		select user_id, user_competition_id, field, created_at
		from user_competition_edit_draft
		where user_id = $1
	`

	d, err := scanEditDraft(r.db.QueryRow(ctx, query, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get user competition edit draft by user id: %w", err)
	}

	return d, nil
}

func (r *Repository) SetEditDraft(
	ctx context.Context, userID, userCompetitionID int64, field model.UserCompetitionEditField,
) error {
	const query = `
		insert into user_competition_edit_draft (user_id, user_competition_id, field)
		values ($1, $2, $3)
		on conflict (user_id) do update set user_competition_id = $2, field = $3, created_at = now()
	`

	_, err := r.db.Exec(ctx, query, userID, userCompetitionID, editFieldToDB(field))
	if err != nil {
		return fmt.Errorf("set user competition edit draft: %w", err)
	}

	return nil
}

func (r *Repository) DeleteEditDraft(ctx context.Context, userID int64) error {
	const query = `delete from user_competition_edit_draft where user_id = $1`

	_, err := r.db.Exec(ctx, query, userID)
	if err != nil {
		return fmt.Errorf("delete user competition edit draft: %w", err)
	}

	return nil
}

// ListCatalogUpcoming returns up to limit published catalog entries whose
// COALESCE(end_date, date) hasn't passed today, soonest first, starting at
// offset, plus whether more exist past this page. city nil means no filter
// (show everything); otherwise it's matched case-insensitively.
func (r *Repository) ListCatalogUpcoming(
	ctx context.Context, today time.Time, city *string, limit, offset int,
) ([]*model.Competition, bool, error) {
	const query = `
		select id, title, date, end_date, city, status, created_by, created_at
		from competition
		where status = $1
		  and coalesce(end_date, date) >= $2
		  and ($3::text is null or lower(city) = lower($3))
		order by date asc, id asc
		limit $4 offset $5
	`

	rows, err := r.db.Query(ctx, query, competitionStatusToDB(model.CompetitionStatusPublished), today, city, limit+1, offset)
	if err != nil {
		return nil, false, fmt.Errorf("list catalog upcoming: %w", err)
	}
	defer rows.Close()

	competitions, err := scanCompetitions(rows)
	if err != nil {
		return nil, false, err
	}

	hasMore := len(competitions) > limit
	if hasMore {
		competitions = competitions[:limit]
	}

	return competitions, hasMore, nil
}

// HasPublishedUpcoming reports whether at least one published catalog
// entry hasn't passed today yet — competition/list uses this to decide
// whether the "🔎 Найти" entry point is even worth showing, without
// paying for a full list it would just discard.
func (r *Repository) HasPublishedUpcoming(ctx context.Context, today time.Time) (bool, error) {
	const query = `
		select exists(
			select 1
			from competition
			where status = $1 and coalesce(end_date, date) >= $2
		)
	`

	var exists bool

	err := r.db.QueryRow(ctx, query, competitionStatusToDB(model.CompetitionStatusPublished), today).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check for published upcoming competitions: %w", err)
	}

	return exists, nil
}

func (r *Repository) GetCompetition(ctx context.Context, id int64) (*model.Competition, error) {
	const query = `
		select id, title, date, end_date, city, status, created_by, created_at
		from competition
		where id = $1
	`

	c, err := scanCompetition(r.db.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get competition by id: %w", err)
	}

	return c, nil
}

// GetPrimarySourceURL returns the organizer-page URL marked primary for a
// competition, if one exists — nil (not an error) if the competition has
// no source recorded as primary.
func (r *Repository) GetPrimarySourceURL(ctx context.Context, competitionID int64) (*string, error) {
	const query = `select url from competition_source where competition_id = $1 and is_primary = true`

	var url string

	err := r.db.QueryRow(ctx, query, competitionID).Scan(&url)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get primary competition source: %w", err)
	}

	return &url, nil
}

// FindSourceByURL looks up which competition (if any) a normalized URL is
// already a known source of — the dedup check competition/submit runs
// before ever creating a new catalog entry.
func (r *Repository) FindSourceByURL(ctx context.Context, url string) (*model.CompetitionSource, error) {
	const query = `select competition_id, url, is_primary from competition_source where url = $1`

	s, err := scanCompetitionSource(r.db.QueryRow(ctx, query, url))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find competition source by url: %w", err)
	}

	return s, nil
}

// FindCandidates returns pending or published competitions within 2 days
// of date in the same city (case-insensitive) — the "Это один из них?"
// list competition/submit shows before ever creating a new catalog entry.
func (r *Repository) FindCandidates(ctx context.Context, date time.Time, city string) ([]*model.Competition, error) {
	const query = `
		select id, title, date, end_date, city, status, created_by, created_at
		from competition
		where status in ($1, $2)
		  and date between $3::date - interval '2 days' and $3::date + interval '2 days'
		  and lower(city) = lower($4)
		order by date asc, id asc
	`

	rows, err := r.db.Query(
		ctx, query, competitionStatusToDB(model.CompetitionStatusPending), competitionStatusToDB(model.CompetitionStatusPublished),
		date, city,
	)
	if err != nil {
		return nil, fmt.Errorf("find candidate competitions: %w", err)
	}
	defer rows.Close()

	return scanCompetitions(rows)
}

// likeEscaper makes a search term match literally inside a LIKE pattern.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// SearchCompetitionsByTitle is the admin's own duplicate-picker — a plain
// substring search, since by the time "🔗 Это дубль" is tapped the
// automatic FindCandidates search (same date/city heuristic) has already
// missed whatever the admin is about to find manually. Rejected entries
// are left out: merging into one would hide the submission from everyone.
func (r *Repository) SearchCompetitionsByTitle(
	ctx context.Context, term string, excludeID int64, limit int,
) ([]*model.Competition, error) {
	const query = `
		select id, title, date, end_date, city, status, created_by, created_at
		from competition
		where id != $1 and status != $2 and title ilike '%' || $3 || '%'
		order by date desc, id desc
		limit $4
	`

	rows, err := r.db.Query(
		ctx, query, excludeID, competitionStatusToDB(model.CompetitionStatusRejected), likeEscaper.Replace(term), limit,
	)
	if err != nil {
		return nil, fmt.Errorf("search competitions by title: %w", err)
	}
	defer rows.Close()

	return scanCompetitions(rows)
}

// SubmitCompetition turns a personal record into a pending catalog entry:
// creates the entry, records the record's URL as its primary source and
// links the two, in one transaction — a half-done submission would leave
// the admin with an entry that has no link and no owner to notify.
func (r *Repository) SubmitCompetition(
	ctx context.Context, c *model.UserCompetition, createdBy int64,
) (*model.Competition, error) {
	if c.URL == nil {
		return nil, fmt.Errorf("user competition %d has no url", c.ID)
	}

	var created *model.Competition

	err := tx.WithTx(ctx, r.db, func(ctx context.Context) error {
		var err error

		created, err = r.CreateCompetition(ctx, c.Title, c.Date, c.EndDate, c.City, createdBy)
		if err != nil {
			return err
		}

		if err := r.AddCompetitionSource(ctx, created.ID, *c.URL, true); err != nil {
			return err
		}

		return r.LinkUserCompetition(ctx, c.ID, created.ID)
	})
	if err != nil {
		return nil, err
	}

	return created, nil
}

// AttachUserCompetition links a personal record to an existing catalog
// entry and records its URL as one more (non-primary) source of that
// entry, in one transaction. A URL that is already some entry's source
// stays where it is.
func (r *Repository) AttachUserCompetition(
	ctx context.Context, userCompetitionID, competitionID int64, url string,
) error {
	return tx.WithTx(ctx, r.db, func(ctx context.Context) error {
		_, err := tx.QuerierFromContext(ctx, r.db).Exec(
			ctx, `
				insert into competition_source (competition_id, url, is_primary)
				values ($1, $2, false)
				on conflict (url) do nothing
			`,
			competitionID, url,
		)
		if err != nil {
			return fmt.Errorf("add competition source: %w", err)
		}

		return r.LinkUserCompetition(ctx, userCompetitionID, competitionID)
	})
}

func (r *Repository) CreateCompetition(
	ctx context.Context, title string, date time.Time, endDate *time.Time, city *string, createdBy int64,
) (*model.Competition, error) {
	const query = `
		insert into competition (title, date, end_date, city, status, created_by)
		values ($1, $2, $3, $4, $5, $6)
		returning id, title, date, end_date, city, status, created_by, created_at
	`

	c, err := scanCompetition(
		tx.QuerierFromContext(ctx, r.db).QueryRow(
			ctx, query, title, date, endDate, city, competitionStatusToDB(model.CompetitionStatusPending), createdBy,
		),
	)
	if err != nil {
		return nil, fmt.Errorf("create competition: %w", err)
	}

	return c, nil
}

// CreateImportedCompetition is CreateCompetition's counterpart for an
// automated import (currently just AJP) — created_by stays NULL, which is
// otherwise never written by any other path, so it doubles as "nobody
// submitted this by hand" for ListPendingUnauthored below. url becomes its
// primary source in the same transaction: an entry left without one
// wouldn't be recognized by the next import, which would add it again.
func (r *Repository) CreateImportedCompetition(
	ctx context.Context, title string, date time.Time, endDate *time.Time, city *string, url string,
) (*model.Competition, error) {
	const query = `
		insert into competition (title, date, end_date, city, status, created_by)
		values ($1, $2, $3, $4, $5, null)
		returning id, title, date, end_date, city, status, created_by, created_at
	`

	var c *model.Competition

	err := tx.WithTx(ctx, r.db, func(ctx context.Context) error {
		var err error

		c, err = scanCompetition(
			tx.QuerierFromContext(ctx, r.db).
				QueryRow(ctx, query, title, date, endDate, city, competitionStatusToDB(model.CompetitionStatusPending)),
		)
		if err != nil {
			return fmt.Errorf("create imported competition: %w", err)
		}

		return r.AddCompetitionSource(ctx, c.ID, url, true)
	})
	if err != nil {
		return nil, err
	}

	return c, nil
}

// importLockKey is an arbitrary fixed id: pg_try_advisory_lock's keyspace is
// shared by everything using this database, so every lock in this project
// needs a constant of its own.
const importLockKey = 725010001

// importLockReleaseTimeout bounds giving the import lock back.
const importLockReleaseTimeout = 5 * time.Second

// TryImportLock makes sure only one import runs at a time, across processes
// — the bot and cmd/cron/competition_import/ajp are two different ones. ok
// is false when another import is already running; otherwise release must be
// called once done.
func (r *Repository) TryImportLock(ctx context.Context) (release func(), ok bool, err error) {
	// The lock belongs to a connection, so it needs one of its own until
	// it's released.
	conn, err := r.db.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire import lock connection: %w", err)
	}

	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, importLockKey).Scan(&ok); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("acquire import lock: %w", err)
	}

	if !ok {
		conn.Release()
		return nil, false, nil
	}

	return func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), importLockReleaseTimeout)
		defer cancel()

		if _, err := conn.Exec(ctx, `select pg_advisory_unlock($1)`, importLockKey); err != nil {
			// Back in the pool the connection would keep the lock held;
			// closing it makes Postgres drop the lock.
			_ = conn.Conn().Close(ctx)
		}

		conn.Release()
	}, true, nil
}

// ListPendingUnauthored returns every pending competition nobody submitted
// by hand (created_by is null — only an automated import ever leaves that),
// ordered by id — that's what lets competition/moderate's own "Смотреть по
// одному" continue from the one it showed last.
func (r *Repository) ListPendingUnauthored(ctx context.Context) ([]*model.Competition, error) {
	const query = `
		select id, title, date, end_date, city, status, created_by, created_at
		from competition
		where status = $1 and created_by is null
		order by id asc
	`

	rows, err := r.db.Query(ctx, query, competitionStatusToDB(model.CompetitionStatusPending))
	if err != nil {
		return nil, fmt.Errorf("list pending unauthored competitions: %w", err)
	}
	defer rows.Close()

	return scanCompetitions(rows)
}

// CreateImportDiff upserts a pending "the source proposes a different
// date/city" note for an already-imported competition — a second import
// run detecting a drift before the admin acts on the first one just
// replaces it with the latest proposal rather than erroring. It always
// ends up undecided: the caller doesn't propose again what the admin has
// already turned down (see DismissImportDiff).
func (r *Repository) CreateImportDiff(
	ctx context.Context, competitionID int64, proposedDate time.Time, proposedEndDate *time.Time, proposedCity *string,
) error {
	const query = `
		insert into competition_import_diff (competition_id, proposed_date, proposed_end_date, proposed_city)
		values ($1, $2, $3, $4)
		on conflict (competition_id) do update set
			proposed_date = excluded.proposed_date,
			proposed_end_date = excluded.proposed_end_date,
			proposed_city = excluded.proposed_city,
			dismissed_at = null,
			created_at = now()
	`

	_, err := r.db.Exec(ctx, query, competitionID, proposedDate, proposedEndDate, proposedCity)
	if err != nil {
		return fmt.Errorf("create competition import diff: %w", err)
	}

	return nil
}

func (r *Repository) GetImportDiff(ctx context.Context, competitionID int64) (*model.CompetitionImportDiff, error) {
	const query = `
		select competition_id, proposed_date, proposed_end_date, proposed_city, dismissed_at, created_at
		from competition_import_diff
		where competition_id = $1
	`

	var d model.CompetitionImportDiff

	err := r.db.QueryRow(ctx, query, competitionID).
		Scan(&d.CompetitionID, &d.ProposedDate, &d.ProposedEndDate, &d.ProposedCity, &d.DismissedAt, &d.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get competition import diff: %w", err)
	}

	return &d, nil
}

// DismissImportDiff is "➡️ Оставить" on a pending competition_import_diff.
// The row stays, marked, so the next import runs recognize the same
// proposal and stay quiet about it.
func (r *Repository) DismissImportDiff(ctx context.Context, competitionID int64) error {
	const query = `update competition_import_diff set dismissed_at = now() where competition_id = $1`

	_, err := r.db.Exec(ctx, query, competitionID)
	if err != nil {
		return fmt.Errorf("dismiss competition import diff: %w", err)
	}

	return nil
}

// ApplyImportDiff is "✏️ Обновить" on a pending competition_import_diff —
// it copies the proposed date/end_date/city onto the competition itself
// and removes the diff row, in one transaction, guarded by the diff row
// still being undecided (a second tap, or a tap after "➡️ Оставить", is a
// silent no-op rather than an error).
func (r *Repository) ApplyImportDiff(ctx context.Context, competitionID int64) (bool, error) {
	var applied bool

	err := tx.WithTx(ctx, r.db, func(ctx context.Context) error {
		q := tx.QuerierFromContext(ctx, r.db)

		tag, err := q.Exec(
			ctx,
			`update competition set date = d.proposed_date, end_date = d.proposed_end_date, city = d.proposed_city
			 from competition_import_diff d
			 where competition.id = $1 and d.competition_id = competition.id and d.dismissed_at is null`,
			competitionID,
		)
		if err != nil {
			return fmt.Errorf("apply proposed date/city: %w", err)
		}

		applied = tag.RowsAffected() > 0

		if !applied {
			return nil
		}

		_, err = q.Exec(ctx, `delete from competition_import_diff where competition_id = $1`, competitionID)
		if err != nil {
			return fmt.Errorf("delete applied competition import diff: %w", err)
		}

		return nil
	})
	if err != nil {
		return false, err
	}

	return applied, nil
}

// AddCompetitionSource records url as a source of a competition.
// model.ErrDuplicateSource means some competition already has it.
func (r *Repository) AddCompetitionSource(ctx context.Context, competitionID int64, url string, isPrimary bool) error {
	const query = `
		insert into competition_source (competition_id, url, is_primary)
		values ($1, $2, $3)
	`

	_, err := tx.QuerierFromContext(ctx, r.db).Exec(ctx, query, competitionID, url, isPrimary)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			return model.ErrDuplicateSource
		}

		return fmt.Errorf("add competition source: %w", err)
	}

	return nil
}

// LinkUserCompetition points an existing personal record at a catalog
// entry — used both when attaching to an existing competition (exact URL
// or candidate match) and right after creating a brand new pending one.
func (r *Repository) LinkUserCompetition(ctx context.Context, userCompetitionID, competitionID int64) error {
	const query = `update user_competition set competition_id = $2, updated_at = now() where id = $1`

	_, err := tx.QuerierFromContext(ctx, r.db).Exec(ctx, query, userCompetitionID, competitionID)
	if err != nil {
		return fmt.Errorf("link user competition: %w", err)
	}

	return nil
}

// ListOwnersByCompetitionID returns the distinct user_ids of every personal
// record currently linked to a competition — more than one submitter can
// end up attached to the same pending entry before it's moderated, and all
// of them need notifying once it is.
func (r *Repository) ListOwnersByCompetitionID(ctx context.Context, competitionID int64) ([]int64, error) {
	const query = `select distinct user_id from user_competition where competition_id = $1`

	rows, err := r.db.Query(ctx, query, competitionID)
	if err != nil {
		return nil, fmt.Errorf("list competition owners: %w", err)
	}
	defer rows.Close()

	var owners []int64

	for rows.Next() {
		var userID int64

		if err := rows.Scan(&userID); err != nil {
			return nil, fmt.Errorf("scan competition owner: %w", err)
		}

		owners = append(owners, userID)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list competition owners: %w", err)
	}

	return owners, nil
}

// SetCompetitionStatus transitions a competition out of "pending" — guarded
// by WHERE status = pending so a second tap of ✅/❌ on an
// already-moderated entry (Telegram can deliver a callback twice) is a
// silent no-op rather than a double notification. updated reports whether
// this call was the one that actually applied the change.
func (r *Repository) SetCompetitionStatus(ctx context.Context, id int64, status model.CompetitionStatus) (bool, error) {
	const query = `update competition set status = $2 where id = $1 and status = $3`

	tag, err := r.db.Exec(ctx, query, id, competitionStatusToDB(status), competitionStatusToDB(model.CompetitionStatusPending))
	if err != nil {
		return false, fmt.Errorf("set competition status: %w", err)
	}

	return tag.RowsAffected() > 0, nil
}

// MergeCompetition folds a pending submission into an existing competition
// the admin picked via "🔗 Это дубль": every competition_source row
// pointing at the pending entry gets repointed and demoted to non-primary
// (the existing entry already has its own primary source — the partial
// unique index would reject a second one), every user_competition row
// gets repointed the same way, and the now-empty pending row is deleted.
// The pending row is locked and its status checked before anything is
// touched, so a tap after it's already been merged (or approved/rejected
// from elsewhere) really is a silent no-op. All of it runs in one
// transaction: a crash halfway must never
// leave a competition_source or user_competition row pointing at a
// competition that no longer exists.
func (r *Repository) MergeCompetition(ctx context.Context, pendingID, existingID int64) (bool, error) {
	var merged bool

	err := tx.WithTx(ctx, r.db, func(ctx context.Context) error {
		q := tx.QuerierFromContext(ctx, r.db)

		var id int64

		err := q.QueryRow(
			ctx, `select id from competition where id = $1 and status = $2 for update`,
			pendingID, competitionStatusToDB(model.CompetitionStatusPending),
		).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock pending competition: %w", err)
		}

		_, err = q.Exec(
			ctx, `update competition_source set competition_id = $2, is_primary = false where competition_id = $1`,
			pendingID, existingID,
		)
		if err != nil {
			return fmt.Errorf("repoint competition sources: %w", err)
		}

		_, err = q.Exec(
			ctx, `update user_competition set competition_id = $2, updated_at = now() where competition_id = $1`,
			pendingID, existingID,
		)
		if err != nil {
			return fmt.Errorf("repoint user competitions: %w", err)
		}

		if _, err := q.Exec(ctx, `delete from competition where id = $1`, pendingID); err != nil {
			return fmt.Errorf("delete pending competition: %w", err)
		}

		merged = true

		return nil
	})
	if err != nil {
		return false, err
	}

	return merged, nil
}

func (r *Repository) GetMergeDraftByUserID(ctx context.Context, userID int64) (*model.CompetitionMergeDraft, error) {
	const query = `
		select user_id, pending_competition_id, created_at
		from competition_merge_draft
		where user_id = $1
	`

	d, err := scanMergeDraft(r.db.QueryRow(ctx, query, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get competition merge draft by user id: %w", err)
	}

	return d, nil
}

func (r *Repository) SetMergeDraft(ctx context.Context, userID, pendingCompetitionID int64) error {
	const query = `
		insert into competition_merge_draft (user_id, pending_competition_id)
		values ($1, $2)
		on conflict (user_id) do update set pending_competition_id = $2, created_at = now()
	`

	_, err := r.db.Exec(ctx, query, userID, pendingCompetitionID)
	if err != nil {
		return fmt.Errorf("set competition merge draft: %w", err)
	}

	return nil
}

func (r *Repository) DeleteMergeDraft(ctx context.Context, userID int64) error {
	const query = `delete from competition_merge_draft where user_id = $1`

	_, err := r.db.Exec(ctx, query, userID)
	if err != nil {
		return fmt.Errorf("delete competition merge draft: %w", err)
	}

	return nil
}

// GetViewFilter looks up the catalog browse screen's active city override
// for userID, if any. ErrNotFound means "no override" — callers should
// fall back to the user's own City field, not treat it as an error.
func (r *Repository) GetViewFilter(ctx context.Context, userID int64) (*model.CatalogViewFilter, error) {
	const query = `select user_id, city, updated_at from catalog_view_filter where user_id = $1`

	f, err := scanViewFilter(r.db.QueryRow(ctx, query, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get catalog view filter by user id: %w", err)
	}

	return f, nil
}

func (r *Repository) SetViewFilter(ctx context.Context, userID int64, city *string) error {
	const query = `
		insert into catalog_view_filter (user_id, city)
		values ($1, $2)
		on conflict (user_id) do update set city = $2, updated_at = now()
	`

	_, err := r.db.Exec(ctx, query, userID, city)
	if err != nil {
		return fmt.Errorf("set catalog view filter: %w", err)
	}

	return nil
}

func (r *Repository) GetCityDraftByUserID(ctx context.Context, userID int64) (*model.CatalogCityDraft, error) {
	const query = `select user_id, created_at from catalog_city_draft where user_id = $1`

	d, err := scanCityDraft(r.db.QueryRow(ctx, query, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get catalog city draft by user id: %w", err)
	}

	return d, nil
}

func (r *Repository) SetCityDraft(ctx context.Context, userID int64) error {
	const query = `
		insert into catalog_city_draft (user_id)
		values ($1)
		on conflict (user_id) do update set created_at = now()
	`

	_, err := r.db.Exec(ctx, query, userID)
	if err != nil {
		return fmt.Errorf("set catalog city draft: %w", err)
	}

	return nil
}

func (r *Repository) DeleteCityDraft(ctx context.Context, userID int64) error {
	const query = `delete from catalog_city_draft where user_id = $1`

	_, err := r.db.Exec(ctx, query, userID)
	if err != nil {
		return fmt.Errorf("delete catalog city draft: %w", err)
	}

	return nil
}

func scanViewFilter(row pgx.Row) (*model.CatalogViewFilter, error) {
	var f model.CatalogViewFilter

	err := row.Scan(&f.UserID, &f.City, &f.UpdatedAt)
	if err != nil {
		return nil, err
	}

	return &f, nil
}

func scanCityDraft(row pgx.Row) (*model.CatalogCityDraft, error) {
	var d model.CatalogCityDraft

	err := row.Scan(&d.UserID, &d.CreatedAt)
	if err != nil {
		return nil, err
	}

	return &d, nil
}

func scanMergeDraft(row pgx.Row) (*model.CompetitionMergeDraft, error) {
	var d model.CompetitionMergeDraft

	err := row.Scan(&d.UserID, &d.PendingCompetitionID, &d.CreatedAt)
	if err != nil {
		return nil, err
	}

	return &d, nil
}

func scanCompetition(row pgx.Row) (*model.Competition, error) {
	var (
		c      model.Competition
		status int16
	)

	err := row.Scan(&c.ID, &c.Title, &c.Date, &c.EndDate, &c.City, &status, &c.CreatedBy, &c.CreatedAt)
	if err != nil {
		return nil, err
	}

	c.Status = competitionStatusFromDB(status)

	return &c, nil
}

func scanCompetitions(rows pgx.Rows) ([]*model.Competition, error) {
	var competitions []*model.Competition

	for rows.Next() {
		c, err := scanCompetition(rows)
		if err != nil {
			return nil, fmt.Errorf("scan competition: %w", err)
		}

		competitions = append(competitions, c)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list competitions: %w", err)
	}

	return competitions, nil
}

func scanCompetitionSource(row pgx.Row) (*model.CompetitionSource, error) {
	var s model.CompetitionSource

	err := row.Scan(&s.CompetitionID, &s.URL, &s.IsPrimary)
	if err != nil {
		return nil, err
	}

	return &s, nil
}

func scanDraft(row pgx.Row) (*model.UserCompetitionDraft, error) {
	var (
		d    model.UserCompetitionDraft
		step int16
	)

	err := row.Scan(&d.ID, &d.UserID, &step, &d.Title, &d.Date, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return nil, err
	}

	d.Step, d.FromCatalog = draftStepFromDB(step)

	return &d, nil
}

func scanEditDraft(row pgx.Row) (*model.UserCompetitionEditDraft, error) {
	var (
		d     model.UserCompetitionEditDraft
		field int16
	)

	err := row.Scan(&d.UserID, &d.UserCompetitionID, &field, &d.CreatedAt)
	if err != nil {
		return nil, err
	}

	d.Field = editFieldFromDB(field)

	return &d, nil
}

func scanUserCompetition(row pgx.Row) (*model.UserCompetition, error) {
	var c model.UserCompetition

	err := row.Scan(
		&c.ID, &c.UserID, &c.CompetitionID, &c.Title, &c.Date, &c.EndDate, &c.City, &c.URL, &c.Result,
		&c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	return &c, nil
}

func scanUserCompetitions(rows pgx.Rows) ([]*model.UserCompetition, error) {
	var competitions []*model.UserCompetition

	for rows.Next() {
		c, err := scanUserCompetition(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user competition: %w", err)
		}

		competitions = append(competitions, c)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list user competitions: %w", err)
	}

	return competitions, nil
}
