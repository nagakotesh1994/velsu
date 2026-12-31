---
id: migrations-and-cli
title: "07. Database Migrations & CLI"
---

:::note Working Tree Status
`pkg/migrate`, `cmd/velsu`, `examples/migrations`, and `integrations/migrate-tests` exist in the current local working tree (verified against real pure-Go SQLite, pending commit/push to `main`).
:::

## What You'll Build

Timestamped SQL migrations created with `cmd/velsu` and executed inside your compiled Go application binary via `migrate.RunCLI(...)` and `embed.FS`.

## Prerequisites

- Go `1.24+`.
- In your own **app repo** (not Velsu core): `github.com/jackc/pgx/v5/stdlib` (PostgreSQL) or `modernc.org/sqlite` (pure-Go SQLite).

## Step 1: Generate a Migration File

```bash
go run ./cmd/velsu make:migration --dir=migrations create_items_table
```

This creates `migrations/<YYYYMMDDHHMMSS>_create_items_table.sql`. Edit it:

```sql
-- +velsu Up
CREATE TABLE IF NOT EXISTS items (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	created_at TEXT NOT NULL
);

-- +velsu Down
DROP TABLE IF EXISTS items;
```

## Step 2: Wire `migrate.RunCLI` into `main.go`

```go
package main

import (
	"context"
	"database/sql"
	"embed"
	"os"
	"os/signal"
	"syscall"

	_ "modernc.org/sqlite" // or _ "github.com/jackc/pgx/v5/stdlib"
	"github.com/nagakotesh1994/velsu/pkg/migrate"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if migrate.IsCLICommand(os.Args[1:]) {
		code := migrate.RunCLI(ctx, os.Args[1:], migrate.CLIConfig{
			FS:  embeddedMigrations,
			Dir: "migrations",
			Env: os.Getenv("APP_ENV"),
			OpenDB: func(ctx context.Context) (*sql.DB, migrate.Dialect, error) {
				db, err := sql.Open("sqlite", "file:app.db?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
				if err != nil {
					return nil, nil, err
				}
				db.SetMaxOpenConns(1)
				return db, migrate.SQLiteDialect{}, nil
			},
		})
		os.Exit(code)
	}
	// Start your Velsu HTTP server here...
}
```

## Run & Test Commands

```bash
go build -o app .
./app migrate:status
./app migrate --dry-run
./app migrate
./app migrate:status
./app migrate:rollback --step=1
```

## Expected Output

```text
VERSION         NAME                BATCH  STATUS  APPLIED AT
20261231000000  create_items_table  1      ran     2026-12-31T08:00:00Z
```

To run the real SQLite integration test module inside Velsu:

```bash
cd integrations/migrate-tests
go test -v -cover ./...
```

## Common Mistakes / Troubleshooting

- **Running `velsu migrate` from the standalone CLI:** Core `cmd/velsu` intentionally bundles no DB drivers—run DB commands via your compiled app binary.
- **Production refusals:** `APP_ENV=production` blocks `migrate`/`migrate:rollback` without `--force`, and blocks `migrate:fresh` without both `--force` and `--allow-destructive`.
- **Checksum drift error:** Never edit an already-applied migration file; create a new migration instead.
