package migratetests

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nagakotesh1994/velsu/pkg/migrate"
	_ "modernc.org/sqlite"
)

func TestCLIEndToEndAgainstRealSQLiteFile(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	migDir := filepath.Join(tmp, "migrations")
	dbPath := filepath.Join(tmp, "cli.db")
	dsn := "file:" + filepath.ToSlash(dbPath) + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"

	openDB := func(context.Context) (*sql.DB, migrate.Dialect, error) {
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			return nil, nil, err
		}
		db.SetMaxOpenConns(1)
		return db, migrate.SQLiteDialect{}, nil
	}

	var out, errBuf bytes.Buffer
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)

	// 1. make:migration rejects path traversal.
	code := migrate.RunCLI(ctx, []string{"make:migration", "--dir=" + migDir, "../evil"}, migrate.CLIConfig{
		Stdout: &out, Stderr: &errBuf, Now: func() time.Time { return now },
	})
	if code == 0 {
		t.Fatal("expected non-zero exit for path traversal")
	}
	errBuf.Reset()
	code = migrate.RunCLI(ctx, []string{"make:migration", "--dir=" + migDir, "a/b"}, migrate.CLIConfig{
		Stdout: &out, Stderr: &errBuf, Now: func() time.Time { return now },
	})
	if code == 0 {
		t.Fatal("expected non-zero exit for slash in name")
	}

	// 2. make:migration creates a valid migration file and populate real SQL.
	out.Reset()
	errBuf.Reset()
	code = migrate.RunCLI(ctx, []string{"make:migration", "--dir=" + migDir, "create_items_table"}, migrate.CLIConfig{
		Stdout: &out, Stderr: &errBuf, Now: func() time.Time { return now },
	})
	if code != 0 {
		t.Fatalf("make:migration failed code=%d err=%s", code, errBuf.String())
	}
	migFile := filepath.Join(migDir, "20261231100000_create_items_table.sql")
	sqlBody := "-- +velsu Up\nCREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL);\n-- +velsu Down\nDROP TABLE items;\n"
	if err := os.WriteFile(migFile, []byte(sqlBody), 0o644); err != nil {
		t.Fatalf("write migration SQL: %v", err)
	}

	// 3. Production guard refuses migrate without --force.
	errBuf.Reset()
	code = migrate.RunCLI(ctx, []string{"migrate", "--dir=" + migDir}, migrate.CLIConfig{
		Env: "production", OpenDB: openDB, Stdout: &out, Stderr: &errBuf,
	})
	if code == 0 || !strings.Contains(errBuf.String(), "--force") {
		t.Fatalf("expected production migrate refusal, got code=%d err=%s", code, errBuf.String())
	}

	// 4. Production migrate succeeds with --force.
	out.Reset()
	errBuf.Reset()
	code = migrate.RunCLI(ctx, []string{"migrate", "--force", "--dir=" + migDir}, migrate.CLIConfig{
		Env: "production", OpenDB: openDB, Stdout: &out, Stderr: &errBuf,
	})
	if code != 0 || !strings.Contains(out.String(), "Migrated: 20261231100000_create_items_table") {
		t.Fatalf("migrate --force failed code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// 5. migrate:status outputs aligned table with version, batch, and status.
	out.Reset()
	errBuf.Reset()
	code = migrate.RunCLI(ctx, []string{"migrate:status", "--dir=" + migDir}, migrate.CLIConfig{
		OpenDB: openDB, Stdout: &out, Stderr: &errBuf,
	})
	if code != 0 {
		t.Fatalf("migrate:status failed code=%d err=%s", code, errBuf.String())
	}
	for _, want := range []string{"VERSION", "NAME", "BATCH", "STATUS", "20261231100000", "create_items_table", "1", "ran"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("status output missing %q:\n%s", want, out.String())
		}
	}

	// 6. Production guard refuses migrate:fresh without both flags.
	errBuf.Reset()
	code = migrate.RunCLI(ctx, []string{"migrate:fresh", "--force", "--dir=" + migDir}, migrate.CLIConfig{
		Env: "production", OpenDB: openDB, Stdout: &out, Stderr: &errBuf,
	})
	if code == 0 || !strings.Contains(errBuf.String(), "--allow-destructive") {
		t.Fatalf("expected production fresh refusal, got code=%d err=%s", code, errBuf.String())
	}

	// 7. migrate:rollback reverts items table.
	out.Reset()
	errBuf.Reset()
	code = migrate.RunCLI(ctx, []string{"migrate:rollback", "--dir=" + migDir}, migrate.CLIConfig{
		OpenDB: openDB, Stdout: &out, Stderr: &errBuf,
	})
	if code != 0 || !strings.Contains(out.String(), "Rolled back: 20261231100000_create_items_table") {
		t.Fatalf("migrate:rollback failed code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// 8. migrate:fresh --force --allow-destructive succeeds in production.
	out.Reset()
	errBuf.Reset()
	code = migrate.RunCLI(ctx, []string{"migrate:fresh", "--force", "--allow-destructive", "--dir=" + migDir}, migrate.CLIConfig{
		Env: "production", OpenDB: openDB, Stdout: &out, Stderr: &errBuf,
	})
	if code != 0 || !strings.Contains(out.String(), "Fresh complete: applied 1") {
		t.Fatalf("migrate:fresh failed code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
}

func TestCLISecretRedactionOnConnectionFailure(t *testing.T) {
	const secret = "super_secret_pw"
	rawDSN := fmt.Sprintf("postgres://user:%s@127.0.0.1:1/db?sslmode=disable", secret)

	var out, errBuf bytes.Buffer
	code := migrate.RunCLI(context.Background(), []string{"migrate", "--dir=" + t.TempDir()}, migrate.CLIConfig{
		Stdout: &out,
		Stderr: &errBuf,
		OpenDB: func(context.Context) (*sql.DB, migrate.Dialect, error) {
			return nil, nil, errors.New("connect failed for " + migrate.RedactDSN(rawDSN))
		},
	})
	if code == 0 {
		t.Fatal("expected non-zero exit code on connection failure")
	}
	if strings.Contains(out.String(), secret) || strings.Contains(errBuf.String(), secret) {
		t.Fatalf("DSN secret leaked in CLI output: out=%q err=%q", out.String(), errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "REDACTED") {
		t.Fatalf("expected REDACTED in stderr, got %q", errBuf.String())
	}
}
