# Database Migrations (`pkg/migrate`) & `velsu` CLI

Velsu ships a **zero-dependency**, Laravel-inspired database migration engine built strictly on Go's `database/sql` and `io/fs` (`embed.FS` or `os.DirFS`).

## Why No Drivers Are Bundled in Core
Core `github.com/nagakotesh1994/velsu` maintains **zero external dependencies**. Because Go links `database/sql` drivers statically, you compile your chosen driver directly into your application binary and wire `migrate.RunCLI(...)` into `main.go`. Production containers/servers then run:

```bash
./your-app migrate --force
./your-app migrate:status
./your-app migrate:rollback --step=1 --force
```

`velsu make:migration` works completely standalone without any driver:

```bash
go run github.com/nagakotesh1994/velsu/cmd/velsu make:migration create_users_table
go run github.com/nagakotesh1994/velsu/cmd/velsu make:migration --format=go backfill_roles
```

## SQL Migration Format

Filenames must follow `<YYYYMMDDHHMMSS>_<slug>.sql` (UTC timestamp + lowercase alphanumeric/underscore slug).

```sql
-- +velsu Up
CREATE TABLE users (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL UNIQUE
);

-- +velsu Down
DROP TABLE users;
```

- `-- +velsu Up` is **required**.
- `-- +velsu Down` is **optional** (omitting it creates a forward-only migration; rollback refuses loudly if targeted).
- `-- +velsu NoTransaction` runs the migration outside `BEGIN`/`COMMIT` (e.g., PostgreSQL `CREATE INDEX CONCURRENTLY`). Always write idempotent SQL (`IF EXISTS` / `IF NOT EXISTS`) when using `NoTransaction`.
- SHA-256 checksums are calculated on **LF-normalized** `Up` SQL so Windows CRLF and Linux LF checkouts produce identical digests. Modifying an already-applied migration fails loudly (`status: modified`).

## Copy-Paste Driver Setup (in your app repo)

### PostgreSQL (`github.com/jackc/pgx/v5/stdlib`)

```go
package main

import (
	"context"
	"database/sql"
	"embed"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/nagakotesh1994/velsu/pkg/migrate"
)

//go:embed database/migrations/*.sql
var migrationsFS embed.FS

func maybeRunMigrations(ctx context.Context) (bool, int) {
	args := os.Args[1:]
	if !migrate.IsCLICommand(args) {
		return false, 0
	}
	code := migrate.RunCLI(ctx, args, migrate.CLIConfig{
		FS:  migrationsFS,
		Dir: "database/migrations",
		Env: os.Getenv("APP_ENV"),
		OpenDB: func(ctx context.Context) (*sql.DB, migrate.Dialect, error) {
			db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
			return db, migrate.PostgresDialect{}, err
		},
	})
	return true, code
}
```

### Pure-Go SQLite (`modernc.org/sqlite`)

```go
import _ "modernc.org/sqlite"

OpenDB: func(ctx context.Context) (*sql.DB, migrate.Dialect, error) {
	db, err := sql.Open("sqlite", "file:app.db?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, nil, err
	}
	// Important for in-memory SQLite (:memory:): keep a single shared connection.
	db.SetMaxOpenConns(1)
	return db, migrate.SQLiteDialect{}, nil
}
```

### MySQL / MariaDB (`github.com/go-sql-driver/mysql`)

Pass `multiStatements=true` in your DSN when a migration contains multiple statements:

```text
user:pass@tcp(localhost:3306)/app?parseTime=true&multiStatements=true
```

> **Note:** MySQL and MariaDB implicitly commit DDL statements (`CREATE TABLE`, `ALTER TABLE`, `DROP TABLE`). Keep each schema change in its own migration file so partial failures are straightforward to recover.

## Safety Guards
- **Tracking table identifier validation:** Strictly matches `^[a-zA-Z_][a-zA-Z0-9_]*$`.
- **Schema/DB-scoped advisory locks:** PostgreSQL (`pg_advisory_lock`/`pg_advisory_unlock`, scoped to `(current_database(), current_schema(), table)`) and MySQL (`GET_LOCK`/`RELEASE_LOCK`, scoped to `(DATABASE(), table)`) run on one dedicated `*sql.Conn`, verify unlock return values, and release via `defer` without masking the original migration error (`errors.Join`).
- **SQLite cross-process fenced lease lock:** `SQLiteDialect.AcquireManagedLock` serializes independent processes via an atomic `<tableName>_lock` lease table (`5m` default TTL, `crypto/rand` owner tokens) using autocommit statements so it never conflicts with `conn.BeginTx`. `Runner` calls `VerifyAndRenew` between steps, after `DropAllObjects`, before `Seed`, and atomically inside `tx` before `Commit()`—returning `ErrLockLost` if ownership expired or was replaced.
- **Single-lock `Fresh`:** Holds one migration exclusivity lock continuously across `DropAllObjects` (skipping `<tableName>_lock` on SQLite, dropping materialized views on Postgres, failing closed if Postgres `current_schema()` is empty), tracking-table recreation, `upLocked`, and optional `Seed`. Rejects `FreshOptions{Seed: true}` when `MaxOpenConns == 1`.
- **Verified FK restoration & tainted connection discard:** SQLite and MySQL `DropAllObjects` read the prior FK setting first, skip disabling when already `0`, restore with `context.WithoutCancel` + 5s timeout, verify the read-back value, and return `ErrForeignKeyRestoreFailed` joined with any primary error. On failure, `Runner.withLockedConn` invokes `conn.Raw(func(any) error { return driver.ErrBadConn })` so `database/sql` discards the physical connection instead of returning it to the pool.
- **Strict dry-run error handling:** `DryRun`/`Status` only treat dialect-specific missing-table errors (`no such table`, SQLSTATE `42P01`, MySQL `1146`) as empty history; permission/connection/cancel errors propagate.
- **Production guards:** `migrate` and `migrate:rollback` refuse in `APP_ENV=production` without `--force`; `migrate:fresh` refuses in `production` unless **both** `--force` and `--allow-destructive` are passed.
- **Multi-format DSN redaction:** `migrate.RedactDSN(dsn)` masks passwords in URL DSNs (`user:pass@`), sensitive URL query params (`password`, `passwd`, `pwd`, `pass`, `secret`, `token`), MySQL driver DSNs (`user:pass@tcp(host)/db`, including alphanumeric usernames), and libpq keyword/value & quoted DSNs (`password=...`).
