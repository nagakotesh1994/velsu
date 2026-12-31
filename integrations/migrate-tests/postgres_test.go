package migratetests

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/nagakotesh1994/velsu/pkg/migrate"
)

func openPostgresIsolatedSchema(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dsn := os.Getenv("VELSU_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("VELSU_TEST_PG_DSN not set")
	}

	var rnd [6]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		t.Fatalf("crypto/rand: %v", err)
	}
	schema := "velsu_test_" + hex.EncodeToString(rnd[:])

	adminDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	ctx := context.Background()
	if _, err := adminDB.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		_ = adminDB.Close()
		t.Fatalf("create schema %s: %v", schema, err)
	}
	t.Cleanup(func() {
		_, _ = adminDB.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		_ = adminDB.Close()
	})

	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	schemaDB, err := sql.Open("pgx", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatalf("open schema postgres: %v", err)
	}
	t.Cleanup(func() { _ = schemaDB.Close() })
	return schemaDB, schema
}

func TestPostgresEndToEndLockingAndNoTransaction(t *testing.T) {
	db, _ := openPostgresIsolatedSchema(t)
	ctx := context.Background()

	fsys := fstest.MapFS{
		"migrations/20261231080000_create_users.sql": {
			Data: []byte(`
-- +velsu Up
CREATE TABLE users (
	id BIGSERIAL PRIMARY KEY,
	email TEXT NOT NULL UNIQUE
);
CREATE FUNCTION velsu_noop() RETURNS void LANGUAGE plpgsql AS $$
BEGIN
	PERFORM 1;
END;
$$;

-- +velsu Down
DROP FUNCTION IF EXISTS velsu_noop();
DROP TABLE IF EXISTS users;
`),
		},
		"migrations/20261231080100_concurrent_idx.sql": {
			Data: []byte(`
-- +velsu NoTransaction
-- +velsu Up
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_users_email_lower ON users (LOWER(email));

-- +velsu Down
DROP INDEX CONCURRENTLY IF EXISTS idx_users_email_lower;
`),
		},
	}

	runner, err := migrate.New(db, migrate.PostgresDialect{})
	if err != nil {
		t.Fatalf("migrate.New: %v", err)
	}
	if err := runner.LoadFromFS(fsys, "migrations"); err != nil {
		t.Fatalf("LoadFromFS: %v", err)
	}

	// 1. Up applies transactional + NoTransaction CREATE INDEX CONCURRENTLY.
	actions, err := runner.Up(ctx, migrate.UpOptions{})
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	if len(actions) != 2 {
		t.Fatalf("expected 2 actions, got %+v", actions)
	}

	// 2. Transactional DDL rollback on partial failure leaves no table behind.
	_ = runner.Register(migrate.Migration{
		Version: "20261231080200",
		Name:    "partial_fail",
		UpSQL:   "CREATE TABLE pg_should_not_exist (id INT); INVALID SQL HERE;",
	})
	if _, err := runner.Up(ctx, migrate.UpOptions{}); err == nil {
		t.Fatal("expected error from invalid SQL migration")
	}
	var regclass sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('pg_should_not_exist')`).Scan(&regclass); err != nil {
		t.Fatalf("check regclass: %v", err)
	}
	if regclass.Valid {
		t.Fatal("pg_should_not_exist must be rolled back by PostgreSQL transactional DDL")
	}

	// 3. Rollback & Fresh using a clean runner without the intentionally broken migration.
	if _, err := runner.Rollback(ctx, migrate.RollbackOptions{}); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	cleanRunner, err := migrate.New(db, migrate.PostgresDialect{})
	if err != nil {
		t.Fatalf("migrate.New cleanRunner: %v", err)
	}
	if err := cleanRunner.LoadFromFS(fsys, "migrations"); err != nil {
		t.Fatalf("LoadFromFS cleanRunner: %v", err)
	}
	freshActions, err := cleanRunner.Fresh(ctx, migrate.FreshOptions{})
	if err != nil || len(freshActions) != 2 {
		t.Fatalf("Fresh: %+v err=%v", freshActions, err)
	}

	// 4. Verify advisory lock serializes / respects context timeout.
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("acquire locker conn: %v", err)
	}
	defer conn.Close()
	release, err := migrate.PostgresDialect{}.AcquireLock(ctx, conn, migrate.DefaultTable)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	shortCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := runner.Up(shortCtx, migrate.UpOptions{}); err == nil {
		_ = release(context.Background())
		t.Fatal("expected second runner to block on advisory lock and time out")
	}
	if err := release(context.Background()); err != nil {
		t.Fatalf("release lock: %v", err)
	}
}

func TestPostgresSchemaScopedLockAndConcurrentRunners(t *testing.T) {
	// MIG-05.02: advisory locks must be scoped per (database, schema, table) so
	// distinct schemas do not block each other, while concurrent runners against
	// the SAME schema serialize cleanly and apply each migration once.
	dbA, _ := openPostgresIsolatedSchema(t)
	dbB, _ := openPostgresIsolatedSchema(t)
	ctx := context.Background()

	// Hold lock on schema A and verify schema B acquires immediately.
	connA, err := dbA.Conn(ctx)
	if err != nil {
		t.Fatalf("dbA.Conn: %v", err)
	}
	defer connA.Close()
	releaseA, err := migrate.PostgresDialect{}.AcquireLock(ctx, connA, migrate.DefaultTable)
	if err != nil {
		t.Fatalf("AcquireLock A: %v", err)
	}

	connB, err := dbB.Conn(ctx)
	if err != nil {
		_ = releaseA(context.Background())
		t.Fatalf("dbB.Conn: %v", err)
	}
	defer connB.Close()
	shortCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	releaseB, err := migrate.PostgresDialect{}.AcquireLock(shortCtx, connB, migrate.DefaultTable)
	if err != nil {
		_ = releaseA(context.Background())
		t.Fatalf("MIG-05.02 regression: schema B blocked by schema A advisory lock: %v", err)
	}
	if err := releaseB(context.Background()); err != nil {
		_ = releaseA(context.Background())
		t.Fatalf("releaseB: %v", err)
	}
	// Calling releaseB a second time must report lock was NOT held (MIG-05.01).
	if err := releaseB(context.Background()); err == nil {
		_ = releaseA(context.Background())
		t.Fatal("expected second pg_advisory_unlock to fail loudly")
	}
	if err := releaseA(context.Background()); err != nil {
		t.Fatalf("releaseA: %v", err)
	}

	// Verify DryRun on empty schema succeeds cleanly (missing table 42P01).
	rDry, err := migrate.New(dbA, migrate.PostgresDialect{})
	if err != nil {
		t.Fatalf("New rDry: %v", err)
	}
	_ = rDry.Register(migrate.Migration{
		Version: "20261231090000",
		Name:    "create_events",
		UpSQL:   `CREATE TABLE events (id BIGSERIAL PRIMARY KEY, note TEXT NOT NULL); INSERT INTO events (note) VALUES ('once');`,
	})
	dry, err := rDry.Up(ctx, migrate.UpOptions{DryRun: true})
	if err != nil || len(dry) != 1 {
		t.Fatalf("DryRun on empty Postgres schema failed: actions=%+v err=%v", dry, err)
	}

	// Concurrent runners on schema A must apply the migration exactly once.
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r, err := migrate.New(dbA, migrate.PostgresDialect{})
			if err != nil {
				errs[idx] = err
				return
			}
			_ = r.Register(migrate.Migration{
				Version: "20261231090000",
				Name:    "create_events",
				UpSQL:   `CREATE TABLE events (id BIGSERIAL PRIMARY KEY, note TEXT NOT NULL); INSERT INTO events (note) VALUES ('once');`,
			})
			_, errs[idx] = r.Up(ctx, migrate.UpOptions{})
		}(i)
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			t.Fatalf("concurrent runner %d failed: %v", i, e)
		}
	}
	var count int
	if err := dbA.QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&count); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected migration applied once, got %d rows", count)
	}
}

func TestPostgresEmptySearchPathDropAllFailsClosed(t *testing.T) {
	// MIG-05.02: DropAllObjects with empty search_path must fail loudly rather
	// than silently dropping 0 objects and returning nil.
	db, _ := openPostgresIsolatedSchema(t)
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SET search_path TO ''`); err != nil {
		t.Fatalf("clear search_path: %v", err)
	}
	if err := (migrate.PostgresDialect{}).DropAllObjects(ctx, conn, migrate.DefaultTable); err == nil {
		t.Fatal("expected DropAllObjects with empty search_path to return an error")
	}
}

func TestPostgresMaterializedViewDroppedOnFresh(t *testing.T) {
	db, _ := openPostgresIsolatedSchema(t)
	ctx := context.Background()
	runner, err := migrate.New(db, migrate.PostgresDialect{})
	if err != nil {
		t.Fatalf("migrate.New: %v", err)
	}
	_ = runner.Register(migrate.Migration{
		Version: "20261231090000",
		Name:    "with_matview",
		UpSQL:   `CREATE TABLE base_t (id INT PRIMARY KEY); CREATE MATERIALIZED VIEW mv_t AS SELECT id FROM base_t;`,
	})
	if _, err := runner.Up(ctx, migrate.UpOptions{}); err != nil {
		t.Fatalf("Up: %v", err)
	}
	if _, err := runner.Fresh(ctx, migrate.FreshOptions{}); err != nil {
		t.Fatalf("Fresh with materialized view failed: %v", err)
	}
}
