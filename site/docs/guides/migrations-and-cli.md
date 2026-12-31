---
id: migrations-and-cli
title: Database Migrations & CLI
---

`pkg/migrate` is a zero-dependency, Laravel-inspired SQL and Go migration engine built strictly on Go's standard `database/sql` and `io/fs` (`embed.FS` or `os.DirFS`).

## Dialects & Static Driver Model

Core Velsu ships built-in dialects for **`PostgresDialect`**, **`SQLiteDialect`**, and **`MySQLDialect`** (`migrate.ParseDialect`). Because Go compiles `database/sql` drivers statically, you import your driver (`github.com/jackc/pgx/v5/stdlib`, `modernc.org/sqlite`, etc.) inside your **application binary** and wire `migrate.RunCLI(...)` into `main.go`.

- `velsu make:migration <name>` works standalone in `cmd/velsu` with zero DB driver.
- DB-executing commands (`migrate`, `migrate:status`, `migrate:rollback`, `migrate:fresh`) run inside your compiled app binary: `./your-app migrate --force`.

## SQL Migration File Format

Filename: `<YYYYMMDDHHMMSS>_<lowercase_slug>.sql` (strict UTC timestamp + slug).

```sql
-- +velsu Up
CREATE TABLE users (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL UNIQUE
);

-- +velsu Down
DROP TABLE users;
```

- `-- +velsu Up` is required; `-- +velsu Down` is optional (forward-only migrations refuse rollback cleanly).
- `-- +velsu NoTransaction` runs outside `BEGIN`/`COMMIT` (e.g., PostgreSQL `CREATE INDEX CONCURRENTLY`).
- Checksums use **LF-normalized** SHA-256 digests so Windows CRLF and Linux LF checkouts match. Modified applied migrations fail loudly (`status: modified`).

## Safety Guarantees

- Tracking table identifier strictly matches `^[a-zA-Z_][a-zA-Z0-9_]*$`.
- PostgreSQL (`pg_advisory_lock`/`pg_advisory_unlock`, scoped to `(current_database(), current_schema(), table)`) and MySQL (`GET_LOCK`/`RELEASE_LOCK`, scoped to `(DATABASE(), table)`) run on one dedicated `*sql.Conn`, verify unlock return values, and release via `defer` with `errors.Join` error preservation.
- SQLite cross-process locking uses an atomic `<tableName>_lock` lease table (`AcquireManagedLock` / `ErrLockLost`) with autocommit statements (no conflict with `conn.BeginTx`) and `VerifyAndRenew` fencing between steps and atomically inside `tx` before `Commit()`.
- `Fresh` holds one migration exclusivity lock continuously across `DropAllObjects` (skipping `<tableName>_lock` on SQLite, dropping materialized views on Postgres, failing closed on empty Postgres `current_schema()`), tracking-table recreation, `upLocked`, and optional `Seed` (rejects `MaxOpenConns(1)` with `Seed`).
- SQLite and MySQL `DropAllObjects` read/restore the prior FK setting via `context.WithoutCancel` + 5s timeout, verify the read-back value, and return `ErrForeignKeyRestoreFailed` joined with any primary error; `withLockedConn` discards tainted physical connections via `driver.ErrBadConn`.
- `DryRun` and `Status` only treat dialect-specific missing-table errors (`no such table`, SQLSTATE `42P01`, MySQL `1146`) as empty history; permission/connection/cancel errors propagate.
- `migrate` and `migrate:rollback` refuse in `APP_ENV=production` without `--force`.
- `migrate:fresh` refuses in `production` unless **both** `--force` and `--allow-destructive` are passed.
- `migrate.RedactDSN(dsn)` masks passwords in URL DSNs, URL query parameters (`password`, `passwd`, `pwd`, `pass`, `secret`, `token`), MySQL driver DSNs (`user:pass@tcp(host)/db`, including alphanumeric usernames), and libpq keyword/value & quoted DSNs (`password=...`).
- Verified live with `-race` against **PostgreSQL `16.16`**, **MySQL `8.0.46`**, and **SQLite** inside `integrations/migrate-tests/`.

:::warning MySQL / MariaDB DDL Note
MySQL and MariaDB implicitly commit DDL statements. Keep each schema change in its own migration file.
:::
