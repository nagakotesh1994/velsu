package migratetests

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nagakotesh1994/velsu/pkg/migrate"
	_ "modernc.org/sqlite"
)

func openMemorySQLite(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open in-memory sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close sqlite: %v", err)
		}
	})
	return db
}

func openFileSQLite(t *testing.T, path string) *sql.DB {
	t.Helper()
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open file sqlite %q: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func tableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var found string
	err := db.QueryRowContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name = ?`, name).Scan(&found)
	if err == sql.ErrNoRows {
		return false
	}
	if err != nil {
		t.Fatalf("check existence of %q: %v", name, err)
	}
	return found == name
}

func TestSQLiteFullLifecycleAndPersistenceAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "lifecycle.db")

	fsys := fstest.MapFS{
		"migrations/20261231080000_create_users.sql": {
			Data: []byte(`
-- +velsu Up
CREATE TABLE users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	email TEXT NOT NULL UNIQUE
);

-- +velsu Down
DROP TABLE users;
`),
		},
		"migrations/20261231080100_create_posts.sql": {
			Data: []byte(`
-- +velsu Up
CREATE TABLE posts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id),
	title TEXT NOT NULL
);

-- +velsu Down
DROP TABLE posts;
`),
		},
	}

	// Step 1: Fresh file DB -> Status shows pending -> Up applies batch 1.
	db1 := openFileSQLite(t, dbPath)
	r1, err := migrate.New(db1, migrate.SQLiteDialect{})
	if err != nil {
		_ = db1.Close()
		t.Fatalf("migrate.New: %v", err)
	}
	if err := r1.LoadFromFS(fsys, "migrations"); err != nil {
		_ = db1.Close()
		t.Fatalf("LoadFromFS: %v", err)
	}
	statuses, err := r1.Status(ctx)
	if err != nil || len(statuses) != 2 || statuses[0].State != migrate.StatePending || statuses[1].State != migrate.StatePending {
		_ = db1.Close()
		t.Fatalf("expected 2 pending statuses, got %+v err=%v", statuses, err)
	}
	actions, err := r1.Up(ctx, migrate.UpOptions{})
	if err != nil || len(actions) != 2 || actions[0].Batch != 1 || actions[1].Batch != 1 {
		_ = db1.Close()
		t.Fatalf("unexpected batch 1 actions: %+v err=%v", actions, err)
	}
	if _, err := db1.ExecContext(ctx, `INSERT INTO users (email) VALUES ('a@velsu.dev')`); err != nil {
		_ = db1.Close()
		t.Fatalf("insert user: %v", err)
	}
	if err := db1.Close(); err != nil {
		t.Fatalf("close db1: %v", err)
	}

	// Step 2: Reopen file DB -> verify state persisted, second Up is no-op, add batch 2.
	db2 := openFileSQLite(t, dbPath)
	defer db2.Close()

	fsys["migrations/20261231080200_create_tags.sql"] = &fstest.MapFile{
		Data: []byte(`
-- +velsu Up
CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL);
-- +velsu Down
DROP TABLE tags;
`),
	}

	r2, err := migrate.New(db2, migrate.SQLiteDialect{})
	if err != nil {
		t.Fatalf("migrate.New db2: %v", err)
	}
	if err := r2.LoadFromFS(fsys, "migrations"); err != nil {
		t.Fatalf("LoadFromFS db2: %v", err)
	}

	statuses2, err := r2.Status(ctx)
	if err != nil {
		t.Fatalf("Status db2: %v", err)
	}
	if statuses2[0].State != migrate.StateRan || statuses2[1].State != migrate.StateRan || statuses2[2].State != migrate.StatePending {
		t.Fatalf("unexpected statuses after reopen: %+v", statuses2)
	}

	actions2, err := r2.Up(ctx, migrate.UpOptions{})
	if err != nil || len(actions2) != 1 || actions2[0].Batch != 2 {
		t.Fatalf("expected single batch 2 migration, got %+v err=%v", actions2, err)
	}
	noop, err := r2.Up(ctx, migrate.UpOptions{})
	if err != nil || len(noop) != 0 {
		t.Fatalf("expected second Up to be no-op, got %+v err=%v", noop, err)
	}

	// Rollback latest batch removes tags only; users row & posts remain intact.
	rb, err := r2.Rollback(ctx, migrate.RollbackOptions{})
	if err != nil || len(rb) != 1 || rb[0].Version != "20261231080200" {
		t.Fatalf("unexpected batch rollback: %+v err=%v", rb, err)
	}
	if tableExists(t, db2, "tags") {
		t.Fatal("tags table should have been dropped by batch 2 rollback")
	}
	var email string
	if err := db2.QueryRowContext(ctx, `SELECT email FROM users WHERE id = 1`).Scan(&email); err != nil || email != "a@velsu.dev" {
		t.Fatalf("batch 1 user data lost after rollback: email=%q err=%v", email, err)
	}

	// Cross-batch --step rollback reverts posts and users.
	rbStep, err := r2.Rollback(ctx, migrate.RollbackOptions{Step: 2})
	if err != nil || len(rbStep) != 2 || rbStep[0].Version != "20261231080100" || rbStep[1].Version != "20261231080000" {
		t.Fatalf("unexpected step=2 rollback: %+v err=%v", rbStep, err)
	}
	if tableExists(t, db2, "users") || tableExists(t, db2, "posts") {
		t.Fatal("expected users and posts dropped after step=2 rollback")
	}
}

func TestSQLiteTransactionalRollbackOnPartialFailure(t *testing.T) {
	ctx := context.Background()
	db := openMemorySQLite(t)

	fsys := fstest.MapFS{
		"migrations/20261231080000_valid_first.sql": {
			Data: []byte("-- +velsu Up\nCREATE TABLE valid_first (id INTEGER PRIMARY KEY);\n-- +velsu Down\nDROP TABLE valid_first;\n"),
		},
		"migrations/20261231080100_partial_fail.sql": {
			Data: []byte("-- +velsu Up\nCREATE TABLE partial_should_not_exist (id INTEGER PRIMARY KEY);\nTHIS IS INVALID SQL;\n"),
		},
	}

	runner, err := migrate.New(db, migrate.SQLiteDialect{})
	if err != nil {
		t.Fatalf("migrate.New: %v", err)
	}
	if err := runner.LoadFromFS(fsys, "migrations"); err != nil {
		t.Fatalf("LoadFromFS: %v", err)
	}

	_, err = runner.Up(ctx, migrate.UpOptions{})
	if err == nil || !strings.Contains(err.Error(), "20261231080100") {
		t.Fatalf("expected error naming failing version 20261231080100, got %v", err)
	}
	if !tableExists(t, db, "valid_first") {
		t.Fatal("earlier valid migration valid_first must remain applied")
	}
	if tableExists(t, db, "partial_should_not_exist") {
		t.Fatal("partial_should_not_exist must have been rolled back by transaction")
	}

	var tracked int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM velsu_migrations`).Scan(&tracked); err != nil {
		t.Fatalf("count tracking rows: %v", err)
	}
	if tracked != 1 {
		t.Fatalf("expected exactly 1 tracking row, got %d", tracked)
	}
}

func TestSQLiteDriftMissingForwardOnlyGoParityAndFresh(t *testing.T) {
	ctx := context.Background()
	db := openMemorySQLite(t)

	fsys := fstest.MapFS{
		"migrations/20261231080000_create_items.sql": {
			Data: []byte("-- +velsu Up\nCREATE TABLE items (id INTEGER PRIMARY KEY, title TEXT NOT NULL);\nCREATE VIEW items_v AS SELECT id, title FROM items;\n-- +velsu Down\nDROP VIEW items_v;\nDROP TABLE items;\n"),
		},
		"migrations/20261231080200_forward_only.sql": {
			Data: []byte("-- +velsu Up\nALTER TABLE items ADD COLUMN note TEXT NOT NULL DEFAULT '';\n"),
		},
	}

	runner, err := migrate.New(db, migrate.SQLiteDialect{}, migrate.WithTable("custom_schema_versions"))
	if err != nil {
		t.Fatalf("migrate.New: %v", err)
	}
	if err := runner.LoadFromFS(fsys, "migrations"); err != nil {
		t.Fatalf("LoadFromFS: %v", err)
	}
	// Register a Go migration sorted BETWEEN the two SQL files.
	if err := runner.Register(migrate.Migration{
		Version: "20261231080100",
		Name:    "seed_item_go",
		UpFunc: func(ctx context.Context, exec migrate.Execer) error {
			_, err := exec.ExecContext(ctx, `INSERT INTO items (id, title) VALUES (1, 'vel')`)
			return err
		},
		DownFunc: func(ctx context.Context, exec migrate.Execer) error {
			_, err := exec.ExecContext(ctx, `DELETE FROM items WHERE id = 1`)
			return err
		},
	}); err != nil {
		t.Fatalf("Register Go migration: %v", err)
	}

	// DryRun must leave DB completely untouched.
	dry, err := runner.Up(ctx, migrate.UpOptions{DryRun: true})
	if err != nil || len(dry) != 3 {
		t.Fatalf("expected 3 dry-run actions, got %+v err=%v", dry, err)
	}
	if tableExists(t, db, "items") || tableExists(t, db, "custom_schema_versions") {
		t.Fatal("DryRun must not create any tables")
	}

	// Apply all 3 sorted cleanly.
	actions, err := runner.Up(ctx, migrate.UpOptions{})
	if err != nil || len(actions) != 3 {
		t.Fatalf("Up: %+v err=%v", actions, err)
	}
	if actions[1].Version != "20261231080100" {
		t.Fatalf("Go migration should run second by version order, got %+v", actions)
	}
	if !tableExists(t, db, "custom_schema_versions") {
		t.Fatal("expected custom tracking table custom_schema_versions")
	}

	// Forward-only migration refuses Rollback cleanly.
	if _, err := runner.Rollback(ctx, migrate.RollbackOptions{Step: 1}); err == nil || !strings.Contains(err.Error(), "forward-only") {
		t.Fatalf("expected forward-only rollback error, got %v", err)
	}

	// Checksum drift detection & missing file detection using a new runner.
	driftedFS := fstest.MapFS{
		"migrations/20261231080000_create_items.sql": {
			Data: []byte("-- +velsu Up\nCREATE TABLE items (id INTEGER PRIMARY KEY, title TEXT NOT NULL, extra TEXT);\n"),
		},
	}
	rDrift, err := migrate.New(db, migrate.SQLiteDialect{}, migrate.WithTable("custom_schema_versions"))
	if err != nil {
		t.Fatalf("New rDrift: %v", err)
	}
	if err := rDrift.LoadFromFS(driftedFS, "migrations"); err != nil {
		t.Fatalf("LoadFromFS rDrift: %v", err)
	}
	st, err := rDrift.Status(ctx)
	if err != nil {
		t.Fatalf("Status rDrift: %v", err)
	}
	foundModified, foundMissing := false, false
	for _, s := range st {
		if s.Version == "20261231080000" && s.State == migrate.StateModified {
			foundModified = true
		}
		if s.Version == "20261231080200" && s.State == migrate.StateMissing {
			foundMissing = true
		}
	}
	if !foundModified || !foundMissing {
		t.Fatalf("expected modified & missing states, got %+v", st)
	}
	if _, err := rDrift.Up(ctx, migrate.UpOptions{}); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error on Up, got %v", err)
	}

	// Fresh drops all tables and views and cleanly re-runs.
	freshActions, err := runner.Fresh(ctx, migrate.FreshOptions{})
	if err != nil || len(freshActions) != 3 {
		t.Fatalf("Fresh: %+v err=%v", freshActions, err)
	}
	if !tableExists(t, db, "items_v") {
		t.Fatal("expected items_v view recreated after Fresh")
	}

	// SQL injection table name rejected before touching DB.
	if _, err := migrate.New(db, migrate.SQLiteDialect{}, migrate.WithTable("bad; DROP TABLE users;--")); err == nil {
		t.Fatal("expected SQL injection table name to be rejected")
	}
}

func TestSQLiteCanceledContextAndRowsErr(t *testing.T) {
	db := openMemorySQLite(t)
	runner, err := migrate.New(db, migrate.SQLiteDialect{})
	if err != nil {
		t.Fatalf("migrate.New: %v", err)
	}
	_ = runner.Register(migrate.Migration{
		Version: "20261231080000",
		Name:    "should_not_run",
		UpSQL:   "CREATE TABLE never_created (id INT);",
	})

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := runner.Up(canceledCtx, migrate.UpOptions{}); err == nil {
		t.Fatal("expected error when running Up with canceled context")
	}
	if tableExists(t, db, "never_created") {
		t.Fatal("migration must not run under canceled context")
	}
}

func TestHelperSQLiteLockSubprocess(t *testing.T) {
	if os.Getenv("VELSU_SQLITE_LOCK_HELPER") != "1" {
		return
	}
	dbPath := os.Getenv("VELSU_SQLITE_LOCK_DB")
	if dbPath == "" {
		t.Fatal("missing VELSU_SQLITE_LOCK_DB")
	}
	db := openFileSQLite(t, dbPath)
	defer db.Close()

	runner, err := migrate.New(db, migrate.SQLiteDialect{})
	if err != nil {
		t.Fatalf("migrate.New: %v", err)
	}
	if err := runner.Register(migrate.Migration{
		Version: "20261231090000",
		Name:    "create_lock_check",
		UpFunc: func(ctx context.Context, exec migrate.Execer) error {
			if _, err := exec.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS lock_check_log (id INTEGER PRIMARY KEY AUTOINCREMENT, note TEXT NOT NULL)`); err != nil {
				return err
			}
			time.Sleep(80 * time.Millisecond)
			_, err := exec.ExecContext(ctx, `INSERT INTO lock_check_log (note) VALUES ('applied')`)
			return err
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := runner.Up(ctx, migrate.UpOptions{}); err != nil {
		t.Fatalf("subprocess Up failed: %v", err)
	}
}

func TestMigrationLockAcrossProcesses(t *testing.T) {
	// MIG-01 regression: two independent OS processes running migrations against
	// the same SQLite file must serialize via a cross-process lock so each
	// migration applies exactly once with zero duplicate/busy errors.
	dbPath := filepath.Join(t.TempDir(), "cross_proc.db")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	outs := make([][]byte, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperSQLiteLockSubprocess$")
			cmd.Env = append(os.Environ(),
				"VELSU_SQLITE_LOCK_HELPER=1",
				"VELSU_SQLITE_LOCK_DB="+dbPath,
			)
			outs[idx], errs[idx] = cmd.CombinedOutput()
		}(i)
	}
	wg.Wait()

	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("subprocess %d failed: %v\noutput:\n%s", i, errs[i], string(outs[i]))
		}
	}

	db := openFileSQLite(t, dbPath)
	defer db.Close()
	var logCount, migCount int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM lock_check_log`).Scan(&logCount); err != nil {
		t.Fatalf("count lock_check_log: %v", err)
	}
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM velsu_migrations`).Scan(&migCount); err != nil {
		t.Fatalf("count velsu_migrations: %v", err)
	}
	if logCount != 1 || migCount != 1 {
		t.Fatalf("expected exactly 1 applied row and 1 log row, got mig=%d log=%d", migCount, logCount)
	}

	// Verify canceled/timed-out context fails cleanly when lock is held.
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer conn.Close()
	release, err := migrate.SQLiteDialect{}.AcquireLock(context.Background(), conn, migrate.DefaultTable)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	db2 := openFileSQLite(t, dbPath)
	defer db2.Close()
	r2, err := migrate.New(db2, migrate.SQLiteDialect{})
	if err != nil {
		t.Fatalf("New r2: %v", err)
	}
	shortCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := r2.Up(shortCtx, migrate.UpOptions{}); err == nil {
		_ = release(context.Background())
		t.Fatal("MIG-01 regression: second runner acquired SQLite lock while already held")
	}
	if err := release(context.Background()); err != nil {
		t.Fatalf("release lock: %v", err)
	}
}

func TestSQLiteMigrationOwnerLoss(t *testing.T) {
	// MIG-01 residual: a holder whose lease expires or is replaced by another
	// owner must fail loudly with ErrLockLost on VerifyAndRenew and Release,
	// without deleting the new owner's row.
	dbPath := filepath.Join(t.TempDir(), "owner_loss.db")
	db := openFileSQLite(t, dbPath)
	defer db.Close()

	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer conn.Close()

	handle, err := migrate.SQLiteDialect{}.AcquireManagedLock(context.Background(), conn, migrate.DefaultTable)
	if err != nil {
		t.Fatalf("AcquireManagedLock: %v", err)
	}

	// Verify active handle renews cleanly while still owned.
	if err := handle.VerifyAndRenew(context.Background()); err != nil {
		t.Fatalf("VerifyAndRenew while owned: %v", err)
	}

	// Simulate lease expiry + takeover by another process.
	future := time.Now().UTC().Add(10 * time.Minute).UnixNano()
	if _, err := conn.ExecContext(context.Background(),
		`UPDATE "velsu_migrations_lock" SET owner = 'other-process', expires_at = ? WHERE id = 1`, future); err != nil {
		t.Fatalf("simulate takeover: %v", err)
	}

	if err := handle.VerifyAndRenew(context.Background()); !errors.Is(err, migrate.ErrLockLost) {
		t.Fatalf("expected ErrLockLost on VerifyAndRenew after takeover, got %v", err)
	}
	if err := handle.Release(context.Background()); !errors.Is(err, migrate.ErrLockLost) {
		t.Fatalf("expected ErrLockLost on Release after takeover, got %v", err)
	}

	// Confirm the new owner's row was NOT deleted.
	var owner string
	if err := conn.QueryRowContext(context.Background(), `SELECT owner FROM "velsu_migrations_lock" WHERE id = 1`).Scan(&owner); err != nil {
		t.Fatalf("read lock owner: %v", err)
	}
	if owner != "other-process" {
		t.Fatalf("stale release clobbered lock owner: got %q, want other-process", owner)
	}
}

func TestSQLiteDryRunIsStrictlyReadOnly(t *testing.T) {
	// R-03: DryRun for both Up and Rollback must not create or mutate the
	// migration tracking table or the SQLite lock table.
	dbPath := filepath.Join(t.TempDir(), "readonly_dryrun.db")
	db := openFileSQLite(t, dbPath)
	defer db.Close()

	runner, err := migrate.New(db, migrate.SQLiteDialect{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_ = runner.Register(migrate.Migration{
		Version: "20261231090000",
		Name:    "init",
		UpSQL:   "CREATE TABLE sample (id INTEGER PRIMARY KEY);",
		DownSQL: "DROP TABLE sample;",
	})

	actions, err := runner.Up(context.Background(), migrate.UpOptions{DryRun: true})
	if err != nil || len(actions) != 1 || !actions[0].DryRun {
		t.Fatalf("Up DryRun unexpected: actions=%+v err=%v", actions, err)
	}
	rb, err := runner.Rollback(context.Background(), migrate.RollbackOptions{DryRun: true})
	if err != nil || len(rb) != 0 {
		t.Fatalf("Rollback DryRun unexpected: rb=%+v err=%v", rb, err)
	}
	var tableCount int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`).Scan(&tableCount); err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tableCount != 0 {
		t.Fatalf("R-03 regression: DryRun created %d table(s) (expected 0)", tableCount)
	}
}

func TestSQLiteUpSeedRunsUnderLock(t *testing.T) {
	// R-01: Up{Seed: true} runs Seed inside the migration lock (rejecting
	// MaxOpenConns(1) cleanly instead of deadlocking or running unlocked).
	dbPath := filepath.Join(t.TempDir(), "up_seed.db")

	dbSingle := openFileSQLite(t, dbPath)
	defer dbSingle.Close()
	rSingle, err := migrate.New(dbSingle, migrate.SQLiteDialect{}, migrate.WithSeed(func(ctx context.Context, db *sql.DB) error {
		return nil
	}))
	if err != nil {
		t.Fatalf("New single: %v", err)
	}
	if _, err := rSingle.Up(context.Background(), migrate.UpOptions{Seed: true}); err == nil {
		t.Fatal("expected Up{Seed: true} on MaxOpenConns(1) to fail loudly")
	}

	dsn := "file:" + filepath.ToSlash(dbPath) + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	dbPool, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open sqlite pool: %v", err)
	}
	defer dbPool.Close()
	dbPool.SetMaxOpenConns(2)

	enteredSeed := make(chan struct{})
	releaseSeed := make(chan struct{})
	rPool, err := migrate.New(dbPool, migrate.SQLiteDialect{}, migrate.WithSeed(func(ctx context.Context, db *sql.DB) error {
		close(enteredSeed)
		<-releaseSeed
		return nil
	}))
	if err != nil {
		t.Fatalf("New pool: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := rPool.Up(context.Background(), migrate.UpOptions{Seed: true})
		done <- err
	}()

	<-enteredSeed
	dbOther, err := sql.Open("sqlite", dsn)
	if err != nil {
		close(releaseSeed)
		t.Fatalf("open other sqlite: %v", err)
	}
	defer dbOther.Close()
	rOther, _ := migrate.New(dbOther, migrate.SQLiteDialect{})
	shortCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, lockErr := rOther.Up(shortCtx, migrate.UpOptions{})
	close(releaseSeed)

	if err := <-done; err != nil {
		t.Fatalf("Up{Seed: true} failed: %v", err)
	}
	if lockErr == nil {
		t.Fatal("R-01 regression: second runner acquired lock while Up Seed was running")
	}
}

func TestSQLiteLongSeedOwnershipLossDetected(t *testing.T) {
	// H-01: when a seed callback overruns the lease and a second process takes
	// ownership, the stale runner must detect ErrLockLost loudly after seed
	// returns without deleting the new owner's lock row.
	dbPath := filepath.Join(t.TempDir(), "long_seed_loss.db")
	dsn := "file:" + filepath.ToSlash(dbPath) + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(2)

	runner, err := migrate.New(db, migrate.SQLiteDialect{}, migrate.WithSeed(func(ctx context.Context, db *sql.DB) error {
		future := time.Now().UTC().Add(10 * time.Minute).UnixNano()
		_, err := db.ExecContext(ctx, `UPDATE "velsu_migrations_lock" SET owner = 'second-runner', expires_at = ? WHERE id = 1`, future)
		return err
	}))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := runner.Register(migrate.Migration{
		Version: "20261231090000",
		Name:    "init",
		UpSQL:   "CREATE TABLE items (id INTEGER PRIMARY KEY);",
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	_, runErr := runner.Up(context.Background(), migrate.UpOptions{Seed: true})
	if !errors.Is(runErr, migrate.ErrLockLost) {
		t.Fatalf("H-01 regression: expected ErrLockLost when seed loses lease, got %v", runErr)
	}
	var owner string
	if err := db.QueryRowContext(context.Background(), `SELECT owner FROM "velsu_migrations_lock" WHERE id = 1`).Scan(&owner); err != nil {
		t.Fatalf("read lock owner: %v", err)
	}
	if owner != "second-runner" {
		t.Fatalf("stale runner clobbered lock owner: got %q, want second-runner", owner)
	}
}
