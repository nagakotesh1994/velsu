package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
)

// DefaultTable is the default schema tracking table name.
const DefaultTable = "velsu_migrations"

var tableNameRegex = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// ValidateTableName ensures the tracking table identifier is strictly alphanumeric
// with underscores to prevent SQL injection via configurable table names.
func ValidateTableName(name string) error {
	if !tableNameRegex.MatchString(name) {
		return fmt.Errorf("migrate: invalid table name %q (must match ^[a-zA-Z_][a-zA-Z0-9_]*$)", name)
	}
	return nil
}

// Dialect encapsulates SQL syntax, placeholder style, advisory locking, and
// destructive reset behavior for a specific database engine.
type Dialect interface {
	Name() string
	SupportsTransactionalDDL() bool
	CreateTableSQL(table string) string
	SelectAppliedSQL(table string) string
	InsertAppliedSQL(table string) string
	DeleteAppliedSQL(table string) string
	MaxBatchSQL(table string) string
	AcquireLock(ctx context.Context, conn *sql.Conn, table string) (release func(context.Context) error, err error)
	DropAllObjects(ctx context.Context, conn *sql.Conn, excludeTable string) error
}

// ParseDialect resolves a dialect name ("postgres"/"postgresql"/"pgx", "sqlite"/"sqlite3",
// "mysql"/"mariadb") into its built-in Dialect implementation.
func ParseDialect(name string) (Dialect, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "postgres", "postgresql", "pgx":
		return PostgresDialect{}, nil
	case "sqlite", "sqlite3":
		return SQLiteDialect{}, nil
	case "mysql", "mariadb":
		return MySQLDialect{}, nil
	default:
		return nil, fmt.Errorf("migrate: unsupported dialect %q (supported: postgres, sqlite, mysql)", name)
	}
}

// PostgresDialect targets PostgreSQL using $N placeholders, transactional DDL,
// and session-level advisory locks scoped to a dedicated *sql.Conn.
type PostgresDialect struct{}

func (PostgresDialect) Name() string                   { return "postgres" }
func (PostgresDialect) SupportsTransactionalDDL() bool { return true }

func (PostgresDialect) CreateTableSQL(table string) string {
	q := quoteDouble(table)
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
	version VARCHAR(14) PRIMARY KEY,
	name VARCHAR(255) NOT NULL,
	batch INTEGER NOT NULL,
	checksum CHAR(64) NOT NULL,
	applied_at TIMESTAMPTZ NOT NULL
)`, q)
}

func (PostgresDialect) SelectAppliedSQL(table string) string {
	return fmt.Sprintf(`SELECT version, name, batch, checksum, applied_at FROM %s ORDER BY version ASC`, quoteDouble(table))
}

func (PostgresDialect) InsertAppliedSQL(table string) string {
	return fmt.Sprintf(`INSERT INTO %s (version, name, batch, checksum, applied_at) VALUES ($1, $2, $3, $4, $5)`, quoteDouble(table))
}

func (PostgresDialect) DeleteAppliedSQL(table string) string {
	return fmt.Sprintf(`DELETE FROM %s WHERE version = $1`, quoteDouble(table))
}

func (PostgresDialect) MaxBatchSQL(table string) string {
	return fmt.Sprintf(`SELECT COALESCE(MAX(batch), 0) FROM %s`, quoteDouble(table))
}

// AcquireLock takes a session-level PostgreSQL advisory lock on conn and returns
// a release function bound to that exact same *sql.Conn.
func (PostgresDialect) AcquireLock(ctx context.Context, conn *sql.Conn, table string) (func(context.Context) error, error) {
	lockID := postgresLockKey(table)
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, lockID); err != nil {
		return nil, fmt.Errorf("migrate: acquire postgres advisory lock: %w", err)
	}
	return func(unlockCtx context.Context) error {
		if _, err := conn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock($1)`, lockID); err != nil {
			return fmt.Errorf("migrate: release postgres advisory lock: %w", err)
		}
		return nil
	}, nil
}

func (PostgresDialect) DropAllObjects(ctx context.Context, conn *sql.Conn, _ string) error {
	// Drop views first, then tables in current_schema().
	views, err := queryStrings(ctx, conn, `SELECT table_name FROM information_schema.views WHERE table_schema = current_schema()`)
	if err != nil {
		return fmt.Errorf("migrate: list postgres views: %w", err)
	}
	for _, v := range views {
		if _, err := conn.ExecContext(ctx, `DROP VIEW IF EXISTS `+quoteDouble(v)+` CASCADE`); err != nil {
			return fmt.Errorf("migrate: drop view %q: %w", v, err)
		}
	}

	tables, err := queryStrings(ctx, conn, `SELECT tablename FROM pg_tables WHERE schemaname = current_schema()`)
	if err != nil {
		return fmt.Errorf("migrate: list postgres tables: %w", err)
	}
	for _, tbl := range tables {
		if _, err := conn.ExecContext(ctx, `DROP TABLE IF EXISTS `+quoteDouble(tbl)+` CASCADE`); err != nil {
			return fmt.Errorf("migrate: drop table %q: %w", tbl, err)
		}
	}
	return nil
}

func postgresLockKey(table string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("velsu_migrate:" + table))
	return int64(h.Sum64())
}

// SQLiteDialect targets SQLite using ? placeholders and transactional DDL.
// Note: For in-memory SQLite (:memory:), configure db.SetMaxOpenConns(1) so all
// queries share the single in-memory database connection.
type SQLiteDialect struct{}

func (SQLiteDialect) Name() string                   { return "sqlite" }
func (SQLiteDialect) SupportsTransactionalDDL() bool { return true }

func (SQLiteDialect) CreateTableSQL(table string) string {
	q := quoteDouble(table)
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
	version TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	batch INTEGER NOT NULL,
	checksum TEXT NOT NULL,
	applied_at TEXT NOT NULL
)`, q)
}

func (SQLiteDialect) SelectAppliedSQL(table string) string {
	return fmt.Sprintf(`SELECT version, name, batch, checksum, applied_at FROM %s ORDER BY version ASC`, quoteDouble(table))
}

func (SQLiteDialect) InsertAppliedSQL(table string) string {
	return fmt.Sprintf(`INSERT INTO %s (version, name, batch, checksum, applied_at) VALUES (?, ?, ?, ?, ?)`, quoteDouble(table))
}

func (SQLiteDialect) DeleteAppliedSQL(table string) string {
	return fmt.Sprintf(`DELETE FROM %s WHERE version = ?`, quoteDouble(table))
}

func (SQLiteDialect) MaxBatchSQL(table string) string {
	return fmt.Sprintf(`SELECT COALESCE(MAX(batch), 0) FROM %s`, quoteDouble(table))
}

func (SQLiteDialect) AcquireLock(_ context.Context, _ *sql.Conn, _ string) (func(context.Context) error, error) {
	return func(context.Context) error { return nil }, nil
}

func (SQLiteDialect) DropAllObjects(ctx context.Context, conn *sql.Conn, _ string) error {
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("migrate: disable sqlite foreign keys: %w", err)
	}
	var restoreErr error
	defer func() {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
			restoreErr = fmt.Errorf("migrate: re-enable sqlite foreign keys: %w", err)
		}
	}()

	views, err := queryStrings(ctx, conn, `SELECT name FROM sqlite_master WHERE type = 'view' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return errors.Join(fmt.Errorf("migrate: list sqlite views: %w", err), restoreErr)
	}
	for _, v := range views {
		if _, err := conn.ExecContext(ctx, `DROP VIEW IF EXISTS `+quoteDouble(v)); err != nil {
			return errors.Join(fmt.Errorf("migrate: drop sqlite view %q: %w", v, err), restoreErr)
		}
	}

	tables, err := queryStrings(ctx, conn, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return errors.Join(fmt.Errorf("migrate: list sqlite tables: %w", err), restoreErr)
	}
	for _, tbl := range tables {
		if _, err := conn.ExecContext(ctx, `DROP TABLE IF EXISTS `+quoteDouble(tbl)); err != nil {
			return errors.Join(fmt.Errorf("migrate: drop sqlite table %q: %w", tbl, err), restoreErr)
		}
	}
	return restoreErr
}

// MySQLDialect targets MySQL / MariaDB using ? placeholders and GET_LOCK /
// RELEASE_LOCK on a dedicated *sql.Conn.
//
// Important: MySQL and MariaDB implicitly commit DDL statements (CREATE/ALTER/DROP).
// Keep each schema change in its own migration so partial failures are easy to recover.
type MySQLDialect struct{}

func (MySQLDialect) Name() string                   { return "mysql" }
func (MySQLDialect) SupportsTransactionalDDL() bool { return false }

func (MySQLDialect) CreateTableSQL(table string) string {
	q := quoteBacktick(table)
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
	version VARCHAR(14) PRIMARY KEY,
	name VARCHAR(255) NOT NULL,
	batch INT NOT NULL,
	checksum CHAR(64) NOT NULL,
	applied_at DATETIME(6) NOT NULL
)`, q)
}

func (MySQLDialect) SelectAppliedSQL(table string) string {
	return fmt.Sprintf(`SELECT version, name, batch, checksum, applied_at FROM %s ORDER BY version ASC`, quoteBacktick(table))
}

func (MySQLDialect) InsertAppliedSQL(table string) string {
	return fmt.Sprintf(`INSERT INTO %s (version, name, batch, checksum, applied_at) VALUES (?, ?, ?, ?, ?)`, quoteBacktick(table))
}

func (MySQLDialect) DeleteAppliedSQL(table string) string {
	return fmt.Sprintf(`DELETE FROM %s WHERE version = ?`, quoteBacktick(table))
}

func (MySQLDialect) MaxBatchSQL(table string) string {
	return fmt.Sprintf(`SELECT COALESCE(MAX(batch), 0) FROM %s`, quoteBacktick(table))
}

func (MySQLDialect) AcquireLock(ctx context.Context, conn *sql.Conn, table string) (func(context.Context) error, error) {
	lockName := mysqlLockName(table)
	var acquired sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK(?, 30)`, lockName).Scan(&acquired); err != nil {
		return nil, fmt.Errorf("migrate: acquire mysql lock %q: %w", lockName, err)
	}
	if !acquired.Valid || acquired.Int64 != 1 {
		return nil, fmt.Errorf("migrate: timed out or failed acquiring mysql lock %q", lockName)
	}
	return func(unlockCtx context.Context) error {
		if _, err := conn.ExecContext(unlockCtx, `SELECT RELEASE_LOCK(?)`, lockName); err != nil {
			return fmt.Errorf("migrate: release mysql lock %q: %w", lockName, err)
		}
		return nil
	}, nil
}

func (MySQLDialect) DropAllObjects(ctx context.Context, conn *sql.Conn, _ string) error {
	if _, err := conn.ExecContext(ctx, `SET FOREIGN_KEY_CHECKS = 0`); err != nil {
		return fmt.Errorf("migrate: disable mysql foreign key checks: %w", err)
	}
	var restoreErr error
	defer func() {
		if _, err := conn.ExecContext(ctx, `SET FOREIGN_KEY_CHECKS = 1`); err != nil {
			restoreErr = fmt.Errorf("migrate: re-enable mysql foreign key checks: %w", err)
		}
	}()

	views, err := queryStrings(ctx, conn, `SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'VIEW'`)
	if err != nil {
		return errors.Join(fmt.Errorf("migrate: list mysql views: %w", err), restoreErr)
	}
	for _, v := range views {
		if _, err := conn.ExecContext(ctx, `DROP VIEW IF EXISTS `+quoteBacktick(v)); err != nil {
			return errors.Join(fmt.Errorf("migrate: drop mysql view %q: %w", v, err), restoreErr)
		}
	}

	tables, err := queryStrings(ctx, conn, `SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'`)
	if err != nil {
		return errors.Join(fmt.Errorf("migrate: list mysql tables: %w", err), restoreErr)
	}
	for _, tbl := range tables {
		if _, err := conn.ExecContext(ctx, `DROP TABLE IF EXISTS `+quoteBacktick(tbl)); err != nil {
			return errors.Join(fmt.Errorf("migrate: drop mysql table %q: %w", tbl, err), restoreErr)
		}
	}
	return restoreErr
}

func mysqlLockName(table string) string {
	// MySQL GET_LOCK names are limited to 64 characters.
	name := "velsu_migrate_" + table
	if len(name) <= 64 {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return "velsu_m_" + hex.EncodeToString(sum[:20])
}

func queryStrings(ctx context.Context, conn *sql.Conn, query string) ([]string, error) {
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func quoteDouble(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

func quoteBacktick(ident string) string {
	return "`" + strings.ReplaceAll(ident, "`", "``") + "`"
}
