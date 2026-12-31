package migrate

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGenerateMigrationFileRejectsPathTraversal(t *testing.T) {
	tmp := t.TempDir()
	now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)

	badNames := []string{"../evil", `..\..\evil`, "sub/file", "BadName", ""}
	for _, bad := range badNames {
		if _, err := GenerateMigrationFile(tmp, bad, "sql", now); err == nil {
			t.Fatalf("expected error for invalid name %q", bad)
		}
	}

	created, err := GenerateMigrationFile(tmp, "create_orders", "sql", now)
	if err != nil {
		t.Fatalf("GenerateMigrationFile sql: %v", err)
	}
	if filepath.Base(created) != "20261231090000_create_orders.sql" {
		t.Fatalf("unexpected filename %q", created)
	}

	createdGo, err := GenerateMigrationFile(tmp, "backfill_orders", "go", now.Add(time.Second))
	if err != nil {
		t.Fatalf("GenerateMigrationFile go: %v", err)
	}
	if filepath.Base(createdGo) != "20261231090001_backfill_orders.go" {
		t.Fatalf("unexpected go filename %q", createdGo)
	}
}

func TestRunCLIEndToEndAndGuards(t *testing.T) {
	tmp := t.TempDir()
	db, _ := openStubDB()
	defer db.Close()

	now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	var out, errBuf bytes.Buffer

	// make:migration works without OpenDB.
	code := RunCLI(context.Background(), []string{"make:migration", "--dir=" + tmp, "create_users"}, CLIConfig{
		Stdout: &out,
		Stderr: &errBuf,
		Now:    func() time.Time { return now },
	})
	if code != 0 || !strings.Contains(out.String(), "20261231090000_create_users.sql") {
		t.Fatalf("make:migration failed code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Production guard blocks migrate without --force.
	errBuf.Reset()
	code = RunCLI(context.Background(), []string{"migrate", "--dir=" + tmp}, CLIConfig{
		Env:    "production",
		Stdout: &out,
		Stderr: &errBuf,
		OpenDB: func(context.Context) (*sql.DB, Dialect, error) {
			return db, PostgresDialect{}, nil
		},
	})
	if code == 0 || !strings.Contains(errBuf.String(), "--force") {
		t.Fatalf("expected production migrate refusal, got code=%d err=%q", code, errBuf.String())
	}

	// Production guard blocks migrate:fresh without both flags.
	errBuf.Reset()
	code = RunCLI(context.Background(), []string{"migrate:fresh", "--force", "--dir=" + tmp}, CLIConfig{
		Env:    "production",
		Stdout: &out,
		Stderr: &errBuf,
		OpenDB: func(context.Context) (*sql.DB, Dialect, error) {
			return db, PostgresDialect{}, nil
		},
	})
	if code == 0 || !strings.Contains(errBuf.String(), "--allow-destructive") {
		t.Fatalf("expected production fresh refusal, got code=%d err=%q", code, errBuf.String())
	}

	// migrate:status prints aligned tabwriter output.
	out.Reset()
	errBuf.Reset()
	code = RunCLI(context.Background(), []string{"migrate:status", "--dir=" + tmp}, CLIConfig{
		Stdout: &out,
		Stderr: &errBuf,
		OpenDB: func(context.Context) (*sql.DB, Dialect, error) {
			d, _ := openStubDB()
			return d, SQLiteDialect{}, nil
		},
	})
	if code != 0 || !strings.Contains(out.String(), "VERSION") || !strings.Contains(out.String(), "pending") {
		t.Fatalf("migrate:status failed code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
}

func TestRedactDSN(t *testing.T) {
	cases := []struct {
		name   string
		dsn    string
		secret string
	}{
		{name: "postgres url", dsn: "postgres://appuser:supersecret@db.example.com:5432/mydb?sslmode=require", secret: "supersecret"},
		{name: "url query password", dsn: "postgres://appuser@db.example.com:5432/mydb?password=querysecret&sslmode=require", secret: "querysecret"},
		{name: "mysql tcp dsn", dsn: "velsu_test:mysqlsecret@tcp(127.0.0.1:3306)/velsu_test?parseTime=true", secret: "mysqlsecret"},
		{name: "mysql alphanumeric user dsn", dsn: "root:rootsecret@tcp(127.0.0.1:3306)/mydb", secret: "rootsecret"},
		{name: "libpq kv dsn", dsn: "host=127.0.0.1 port=5432 user=postgres password=kvsecret dbname=velsu", secret: "kvsecret"},
		{name: "libpq quoted password", dsn: "host=127.0.0.1 user=postgres password='spaced secret' dbname=velsu", secret: "spaced secret"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactDSN(tc.dsn)
			if strings.Contains(got, tc.secret) || !strings.Contains(got, "REDACTED") {
				t.Fatalf("expected secret %q redacted in %q, got %q", tc.secret, tc.dsn, got)
			}
		})
	}
	noPwd := "postgres://appuser@localhost:5432/mydb"
	if RedactDSN(noPwd) != noPwd {
		t.Fatalf("expected DSN without password unchanged, got %q", RedactDSN(noPwd))
	}
}
