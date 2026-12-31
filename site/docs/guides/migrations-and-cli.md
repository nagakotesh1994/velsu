---
id: migrations-and-cli
title: Database Migrations & CLI
---

:::note Working Tree Status
`pkg/migrate`, `cmd/velsu`, `examples/migrations`, and `integrations/migrate-tests` are implemented and verified locally in the working tree (pending commit/push to `main`).
:::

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
- PostgreSQL (`pg_advisory_lock`/`unlock`) and MySQL (`GET_LOCK`/`RELEASE_LOCK`) run on one dedicated `*sql.Conn` with `defer` unlock and `errors.Join` error preservation.
- `migrate` and `migrate:rollback` refuse in `APP_ENV=production` without `--force`.
- `migrate:fresh` refuses in `production` unless **both** `--force` and `--allow-destructive` are passed.
- `migrate.RedactDSN(dsn)` masks URL DSN passwords before logging.

:::warning MySQL / MariaDB DDL Note
MySQL and MariaDB implicitly commit DDL statements. Keep each schema change in its own migration file.
:::
