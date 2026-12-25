//go:build integration

// Package testdb gives repository tests a real Postgres database of their
// own. What these tests check — constraints, transactions, "where user_id"
// — lives in the SQL itself, so a mock would prove nothing.
package testdb

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/khambek-archakov/jitLog/internal/model"
	userrepo "github.com/khambek-archakov/jitLog/internal/repository/user"
)

const setupTimeout = 30 * time.Second

// New returns a pool to a fresh copy of the database TEST_DATABASE_URL
// points at, dropped again once the test is over. The source database only
// has to have the migrations applied; it is copied, never written to.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("TEST_DATABASE_URL is not set — see «Тесты» in README.md")
	}

	ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
	defer cancel()

	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)

	source := cfg.ConnConfig.Database
	name := source + "_" + strings.ToLower(rand.Text()[:12])

	// Postgres refuses to copy a database somebody is connected to, so the
	// copying itself goes through the maintenance one.
	adminCfg := cfg.ConnConfig.Copy()
	adminCfg.Database = "postgres"

	exec(ctx, t, adminCfg, "create database "+pgx.Identifier{name}.Sanitize()+" template "+pgx.Identifier{source}.Sanitize())

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
		defer cancel()

		exec(ctx, t, adminCfg, "drop database if exists "+pgx.Identifier{name}.Sanitize()+" with (force)")
	})

	cfg.ConnConfig.Database = name

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	return pool
}

// NewUser creates a user to own the test's records.
func NewUser(t *testing.T, pool *pgxpool.Pool, telegramID int64) *model.User {
	t.Helper()

	u, err := userrepo.New(pool).Create(context.Background(), telegramID, nil)
	require.NoError(t, err)

	return u
}

// FailDeletes makes every delete from table fail, to see what a transaction
// leaves behind when its last step doesn't go through.
func FailDeletes(t *testing.T, pool *pgxpool.Pool, table string) {
	t.Helper()

	_, err := pool.Exec(context.Background(), `
		create function fail_delete() returns trigger language plpgsql as
		$$ begin raise exception 'delete failed on purpose'; end $$;

		create trigger fail_delete before delete on `+pgx.Identifier{table}.Sanitize()+`
		for each row execute function fail_delete();
	`)
	require.NoError(t, err)
}

func exec(ctx context.Context, t *testing.T, cfg *pgx.ConnConfig, query string) {
	t.Helper()

	conn, err := pgx.ConnectConfig(ctx, cfg)
	require.NoError(t, err)

	defer func() { _ = conn.Close(ctx) }()

	_, err = conn.Exec(ctx, query)
	require.NoError(t, err)
}
