# Velsu Migration Integration Tests

Isolated Go module for real database integration tests so core `github.com/nagakotesh1994/velsu` keeps **zero external dependencies**.

## Run SQLite & CLI Tests (No external services needed)

```powershell
Set-Location D:\Velsu\integrations\migrate-tests
go vet ./...
go test -v -cover ./...
```

On Linux / macOS (with CGO enabled):

```bash
cd integrations/migrate-tests
go vet ./...
go test -v -race -cover ./...
```

## Run Optional Local PostgreSQL Tests

Use a **disposable test database** (the test creates and drops its own temporary `velsu_test_<rand>` schema via `t.Cleanup`).

**Windows (PowerShell):**

```powershell
$env:VELSU_TEST_PG_DSN="postgres://postgres:yourpass@127.0.0.1:5432/velsu_test?sslmode=disable"
Set-Location D:\Velsu\integrations\migrate-tests
go test -v ./...
```

**Linux / macOS:**

```bash
cd integrations/migrate-tests
VELSU_TEST_PG_DSN="postgres://postgres:yourpass@127.0.0.1:5432/velsu_test?sslmode=disable" go test -v ./...
```

When `VELSU_TEST_PG_DSN` is unset, the PostgreSQL tests cleanly skip via `t.Skip`.

## Run Optional Local MySQL Tests

Use a **disposable test database** (uses `github.com/go-sql-driver/mysql v1.11.0` strictly inside this isolated module).

**Windows (PowerShell):**

```powershell
$env:VELSU_TEST_MYSQL_DSN="velsu_test:yourpass@tcp(127.0.0.1:3306)/velsu_test"
Set-Location D:\Framework\velsu\integrations\migrate-tests
go test -v ./...
```

**Linux / macOS:**

```bash
cd integrations/migrate-tests
VELSU_TEST_MYSQL_DSN="velsu_test:yourpass@tcp(127.0.0.1:3306)/velsu_test" go test -v -race ./...
```

When `VELSU_TEST_MYSQL_DSN` is unset, `TestMySQLEndToEndLockingAndFKRestore` cleanly skips via `t.Skip`.
