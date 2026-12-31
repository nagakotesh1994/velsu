package migratetests

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/nagakotesh1994/velsu/pkg/migrate"
)

func openMySQLIsolatedDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("VELSU_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("VELSU_TEST_MYSQL_DSN not set")
	}

	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		t.Fatalf("crypto/rand: %v", err)
	}
	dbName := "velsu_test_" + hex.EncodeToString(rnd[:])

	// Connect using the provided DSN directly (expecting it to target a disposable
	// database the test user owns, e.g. velsu_test). If the user has CREATE DATABASE
	// privilege, isolate further; otherwise run directly inside the configured DB.
	db, err := sql.Open("mysql", ensureMySQLParams(dsn))
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "CREATE DATABASE `"+dbName+"`"); err == nil {
		t.Cleanup(func() {
			_, _ = db.ExecContext(context.Background(), "DROP DATABASE IF EXISTS `"+dbName+"`")
			_ = db.Close()
		})
		// Switch DSN to the isolated database.
		if slash := strings.LastIndex(dsn, "/"); slash >= 0 {
			rest := dsn[slash+1:]
			q := ""
			if qi := strings.Index(rest, "?"); qi >= 0 {
				q = rest[qi:]
			}
			isoDSN := ensureMySQLParams(dsn[:slash+1] + dbName + q)
			isoDB, err := sql.Open("mysql", isoDSN)
			if err != nil {
				t.Fatalf("open isolated mysql db: %v", err)
			}
			t.Cleanup(func() { _ = isoDB.Close() })
			return isoDB
		}
	}

	t.Cleanup(func() { _ = db.Close() })
	return db
}

func ensureMySQLParams(dsn string) string {
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	if !strings.Contains(dsn, "parseTime=") {
		dsn += sep + "parseTime=true"
		sep = "&"
	}
	if !strings.Contains(dsn, "multiStatements=") {
		dsn += sep + "multiStatements=true"
	}
	return dsn
}

func TestMySQLEndToEndLockingAndFKRestore(t *testing.T) {
	db := openMySQLIsolatedDB(t)
	ctx := context.Background()

	// Ensure a clean starting state if running inside a shared disposable DB.
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	if err := (migrate.MySQLDialect{}).DropAllObjects(ctx, conn, migrate.DefaultTable); err != nil {
		_ = conn.Close()
		t.Fatalf("initial DropAllObjects: %v", err)
	}
	_ = conn.Close()

	fsys := fstest.MapFS{
		"migrations/20261231080000_create_users.sql": {
			Data: []byte(`
-- +velsu Up
CREATE TABLE users (
	id BIGINT AUTO_INCREMENT PRIMARY KEY,
	email VARCHAR(255) NOT NULL UNIQUE
) ENGINE=InnoDB;

-- +velsu Down
DROP TABLE IF EXISTS users;
`),
		},
		"migrations/20261231080100_create_posts.sql": {
			Data: []byte(`
-- +velsu Up
CREATE TABLE posts (
	id BIGINT AUTO_INCREMENT PRIMARY KEY,
	user_id BIGINT NOT NULL,
	title VARCHAR(255) NOT NULL,
	CONSTRAINT fk_posts_user FOREIGN KEY (user_id) REFERENCES users(id)
) ENGINE=InnoDB;
CREATE VIEW posts_view AS SELECT id, title FROM posts;

-- +velsu Down
DROP VIEW IF EXISTS posts_view;
DROP TABLE IF EXISTS posts;
`),
		},
	}

	runner, err := migrate.New(db, migrate.MySQLDialect{})
	if err != nil {
		t.Fatalf("migrate.New: %v", err)
	}
	if err := runner.LoadFromFS(fsys, "migrations"); err != nil {
		t.Fatalf("LoadFromFS: %v", err)
	}

	// 1. DryRun against empty DB (missing tracking table 1146) returns pending plan.
	dry, err := runner.Up(ctx, migrate.UpOptions{DryRun: true})
	if err != nil || len(dry) != 2 {
		t.Fatalf("DryRun on empty MySQL DB: actions=%+v err=%v", dry, err)
	}

	// 2. Apply migrations + verify idempotent second Up.
	actions, err := runner.Up(ctx, migrate.UpOptions{})
	if err != nil || len(actions) != 2 {
		t.Fatalf("Up: actions=%+v err=%v", actions, err)
	}
	noop, err := runner.Up(ctx, migrate.UpOptions{})
	if err != nil || len(noop) != 0 {
		t.Fatalf("second Up should be no-op: actions=%+v err=%v", noop, err)
	}

	// 3. Fresh drops FK-constrained tables + view, restores FOREIGN_KEY_CHECKS=1, and rebuilds.
	freshActions, err := runner.Fresh(ctx, migrate.FreshOptions{})
	if err != nil || len(freshActions) != 2 {
		t.Fatalf("Fresh: actions=%+v err=%v", freshActions, err)
	}
	var fkCheck int64
	if err := db.QueryRowContext(ctx, `SELECT @@SESSION.foreign_key_checks`).Scan(&fkCheck); err != nil {
		t.Fatalf("check @@SESSION.foreign_key_checks: %v", err)
	}
	if fkCheck != 1 {
		t.Fatalf("expected @@SESSION.foreign_key_checks=1 after Fresh, got %d", fkCheck)
	}

	// 4. Verify prior FOREIGN_KEY_CHECKS=0 is NOT forced to 1.
	cOff, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn cOff: %v", err)
	}
	if _, err := cOff.ExecContext(ctx, `SET FOREIGN_KEY_CHECKS = 0`); err != nil {
		_ = cOff.Close()
		t.Fatalf("disable fk on cOff: %v", err)
	}
	if err := (migrate.MySQLDialect{}).DropAllObjects(ctx, cOff, migrate.DefaultTable); err != nil {
		_ = cOff.Close()
		t.Fatalf("DropAllObjects with prior FK=0: %v", err)
	}
	var fkAfterOff int64
	if err := cOff.QueryRowContext(ctx, `SELECT @@SESSION.foreign_key_checks`).Scan(&fkAfterOff); err != nil {
		_ = cOff.Close()
		t.Fatalf("read fk after DropAllObjects: %v", err)
	}
	_ = cOff.Close()
	if fkAfterOff != 0 {
		t.Fatalf("expected prior FK=0 preserved, got %d", fkAfterOff)
	}

	// Rebuild cleanly after DropAllObjects.
	if _, err := runner.Up(ctx, migrate.UpOptions{}); err != nil {
		t.Fatalf("Up after DropAllObjects: %v", err)
	}

	// 5. Rollback reverts both migrations cleanly.
	rb, err := runner.Rollback(ctx, migrate.RollbackOptions{})
	if err != nil || len(rb) != 2 {
		t.Fatalf("Rollback: actions=%+v err=%v", rb, err)
	}

	// 6. Verify GET_LOCK / RELEASE_LOCK serializes a second concurrent runner.
	lockConn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn lockConn: %v", err)
	}
	defer lockConn.Close()
	release, err := migrate.MySQLDialect{}.AcquireLock(ctx, lockConn, migrate.DefaultTable)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	shortCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	if _, err := runner.Up(shortCtx, migrate.UpOptions{}); err == nil {
		_ = release(context.Background())
		t.Fatal("expected second runner to block on MySQL GET_LOCK and time out")
	}
	if err := release(context.Background()); err != nil {
		t.Fatalf("RELEASE_LOCK failed: %v", err)
	}
}
