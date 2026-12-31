package migrate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
	"time"
)

// DefaultTable is the default schema tracking table name.
const DefaultTable = "velsu_migrations"

// ErrForeignKeyRestoreFailed is returned (joined with any primary drop error)
// when restoring foreign-key enforcement fails or cannot be verified at the end
// of DropAllObjects. When returned through Runner.withLockedConn, Velsu invokes
// conn.Raw returning driver.ErrBadConn so database/sql discards the tainted
// physical connection instead of returning it to the pool.
var ErrForeignKeyRestoreFailed = errors.New("migrate: failed to restore foreign key setting")

// ErrLockLost is returned when a migration runner detects that it no longer
// owns its migration lease (for example after lease expiry or external takeover).
var ErrLockLost = errors.New("migrate: migration lock ownership lost")

// LockHandle represents an acquired migration lease with explicit fencing/renewal
// and owner-scoped release.
type LockHandle interface {
	// VerifyAndRenew confirms this handle still owns the lock and extends its lease.
	// Returns ErrLockLost if ownership has expired or been replaced.
	VerifyAndRenew(ctx context.Context) error
	// Release releases the lock if still owned by this handle.
	// Returns ErrLockLost if the lock was no longer held by this handle.
	Release(ctx context.Context) error
}

// LockOwner is optionally implemented by Dialects that provide fenced/renewable
// lease handles so Runner can verify and extend ownership between migration steps.
type LockOwner interface {
	AcquireManagedLock(ctx context.Context, conn *sql.Conn, table string) (LockHandle, error)
}

var (
	tableNameRegex         = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	sqliteLockLease        = 5 * time.Minute
	sqliteLockPollInterval = 10 * time.Millisecond
)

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

// AcquireLock takes a session-level PostgreSQL advisory lock scoped to
// (current_database(), current_schema(), table) on conn and returns a release
// function bound to that exact same *sql.Conn that verifies the boolean unlock
// return value (MIG-05.01, MIG-05.02).
func (PostgresDialect) AcquireLock(ctx context.Context, conn *sql.Conn, table string) (func(context.Context) error, error) {
	var dbName, schemaName string
	if err := conn.QueryRowContext(ctx, `SELECT current_database(), COALESCE(current_schema(), '')`).Scan(&dbName, &schemaName); err != nil {
		return nil, fmt.Errorf("migrate: inspect postgres database/schema for lock: %w", err)
	}
	lockID := postgresLockKey(dbName, schemaName, table)
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, lockID); err != nil {
		return nil, fmt.Errorf("migrate: acquire postgres advisory lock: %w", err)
	}
	return func(unlockCtx context.Context) error {
		var unlocked bool
		if err := conn.QueryRowContext(unlockCtx, `SELECT pg_advisory_unlock($1)`, lockID).Scan(&unlocked); err != nil {
			return fmt.Errorf("migrate: release postgres advisory lock: %w", err)
		}
		if !unlocked {
			return fmt.Errorf("migrate: postgres advisory lock %d was not held during unlock", lockID)
		}
		return nil
	}, nil
}

func (PostgresDialect) DropAllObjects(ctx context.Context, conn *sql.Conn, _ string) error {
	var schemaName string
	if err := conn.QueryRowContext(ctx, `SELECT COALESCE(current_schema(), '')`).Scan(&schemaName); err != nil {
		return fmt.Errorf("migrate: read postgres current_schema(): %w", err)
	}
	if schemaName == "" {
		return errors.New("migrate: postgres current_schema() is empty; set search_path before DropAllObjects")
	}

	// Drop materialized views, regular views, then tables in current_schema().
	matViews, err := queryStrings(ctx, conn, `SELECT matviewname FROM pg_matviews WHERE schemaname = current_schema()`)
	if err != nil {
		return fmt.Errorf("migrate: list postgres materialized views: %w", err)
	}
	for _, mv := range matViews {
		if _, err := conn.ExecContext(ctx, `DROP MATERIALIZED VIEW IF EXISTS `+quoteDouble(mv)+` CASCADE`); err != nil {
			return fmt.Errorf("migrate: drop materialized view %q: %w", mv, err)
		}
	}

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

func postgresLockKey(dbName, schemaName, table string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("velsu_migrate:" + dbName + ":" + schemaName + ":" + table))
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

// AcquireLock serializes migrations across independent processes and connections
// using an atomic lease row in "<tableName>_lock" via autocommit SQL statements
// so it does not conflict with per-migration conn.BeginTx transactions.
func (d SQLiteDialect) AcquireLock(ctx context.Context, conn *sql.Conn, table string) (func(context.Context) error, error) {
	handle, err := d.AcquireManagedLock(ctx, conn, table)
	if err != nil {
		return nil, err
	}
	return handle.Release, nil
}

// AcquireManagedLock acquires a fenced, renewable SQLite lease handle backed by
// "<tableName>_lock". Runner calls VerifyAndRenew between migration steps and
// before committing transactions so a holder whose lease expired or was replaced
// fails loudly with ErrLockLost instead of continuing to mutate the database.
func (SQLiteDialect) AcquireManagedLock(ctx context.Context, conn *sql.Conn, table string) (LockHandle, error) {
	if err := ValidateTableName(table); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("migrate: acquire sqlite lock: %w", err)
	}

	lockTable := table + "_lock"
	quoted := quoteDouble(lockTable)
	createSQL := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	owner TEXT NOT NULL,
	acquired_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
)`, quoted)

	for {
		_, err := conn.ExecContext(ctx, createSQL)
		if err == nil {
			break
		}
		if !isSQLiteBusyError(err) || ctx.Err() != nil {
			return nil, fmt.Errorf("migrate: ensure sqlite lock table %q: %w", lockTable, err)
		}
		if err := waitPoll(ctx, sqliteLockPollInterval); err != nil {
			return nil, fmt.Errorf("migrate: acquire sqlite lock %q: %w", lockTable, err)
		}
	}

	var rnd [16]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, fmt.Errorf("migrate: generate sqlite lock owner: %w", err)
	}
	owner := hex.EncodeToString(rnd[:])

	claimSQL := fmt.Sprintf(`INSERT INTO %s (id, owner, acquired_at, expires_at)
VALUES (1, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	owner = excluded.owner,
	acquired_at = excluded.acquired_at,
	expires_at = excluded.expires_at
WHERE %s.expires_at <= excluded.acquired_at`, quoted, quoted)

	for {
		now := time.Now().UTC().UnixNano()
		expires := now + sqliteLockLease.Nanoseconds()
		res, err := conn.ExecContext(ctx, claimSQL, owner, now, expires)
		if err != nil {
			if !isSQLiteBusyError(err) || ctx.Err() != nil {
				return nil, fmt.Errorf("migrate: acquire sqlite lock %q: %w", lockTable, err)
			}
		} else if affected, affErr := res.RowsAffected(); affErr == nil && affected == 1 {
			return &sqliteLockHandle{
				conn:      conn,
				lockTable: lockTable,
				quoted:    quoted,
				owner:     owner,
			}, nil
		}
		if err := waitPoll(ctx, sqliteLockPollInterval); err != nil {
			return nil, fmt.Errorf("migrate: timed out acquiring sqlite lock %q: %w", lockTable, err)
		}
	}
}

type sqliteLockHandle struct {
	conn      *sql.Conn
	lockTable string
	quoted    string
	owner     string
}

func (h *sqliteLockHandle) VerifyAndRenew(ctx context.Context) error {
	return h.verifyAndRenewExec(ctx, h.conn)
}

// verifyAndRenewExec atomically confirms ownership and extends expires_at on
// either *sql.Conn (between steps) or *sql.Tx (immediately before Commit).
func (h *sqliteLockHandle) verifyAndRenewExec(ctx context.Context, exec Execer) error {
	renewSQL := fmt.Sprintf(`UPDATE %s SET expires_at = ? WHERE id = 1 AND owner = ? AND expires_at > ?`, h.quoted)
	for {
		now := time.Now().UTC().UnixNano()
		expires := now + sqliteLockLease.Nanoseconds()
		res, err := exec.ExecContext(ctx, renewSQL, expires, h.owner, now)
		if err != nil {
			if !isSQLiteBusyError(err) || ctx.Err() != nil {
				return fmt.Errorf("migrate: renew sqlite lock %q: %w", h.lockTable, err)
			}
			if waitErr := waitPoll(ctx, sqliteLockPollInterval); waitErr != nil {
				return fmt.Errorf("migrate: renew sqlite lock %q: %w", h.lockTable, errors.Join(err, waitErr))
			}
			continue
		}
		affected, affErr := res.RowsAffected()
		if affErr != nil {
			return fmt.Errorf("migrate: verify sqlite lock %q: %w", h.lockTable, affErr)
		}
		if affected != 1 {
			return fmt.Errorf("%w: sqlite lock %q owned by another runner or expired", ErrLockLost, h.lockTable)
		}
		return nil
	}
}

func (h *sqliteLockHandle) Release(unlockCtx context.Context) error {
	releaseSQL := fmt.Sprintf(`DELETE FROM %s WHERE id = 1 AND owner = ?`, h.quoted)
	for {
		res, delErr := h.conn.ExecContext(unlockCtx, releaseSQL, h.owner)
		if delErr == nil {
			if affected, affErr := res.RowsAffected(); affErr == nil && affected == 0 {
				return fmt.Errorf("%w: sqlite lock %q was no longer held at release", ErrLockLost, h.lockTable)
			}
			return nil
		}
		if !isSQLiteBusyError(delErr) || unlockCtx.Err() != nil {
			return fmt.Errorf("migrate: release sqlite lock %q: %w", h.lockTable, delErr)
		}
		if waitErr := waitPoll(unlockCtx, sqliteLockPollInterval); waitErr != nil {
			return fmt.Errorf("migrate: release sqlite lock %q: %w", h.lockTable, errors.Join(delErr, waitErr))
		}
	}
}

func isSQLiteBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked")
}

func waitPoll(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// DropAllObjects drops all user views and tables in SQLite while preserving the
// active migration lock table (<excludeTable>_lock) so Fresh retains exclusivity
// continuously across drop and rebuild.
//
// Foreign-key restoration uses a named return, a bounded non-canceled context
// (context.WithoutCancel + 5s timeout), and post-restore read verification.
// If restoration or verification fails, ErrForeignKeyRestoreFailed is joined
// into retErr and Runner.withLockedConn discards the physical connection via
// conn.Raw returning driver.ErrBadConn.
func (d SQLiteDialect) DropAllObjects(ctx context.Context, conn *sql.Conn, excludeTable string) error {
	return d.dropAllObjectsFenced(ctx, conn, excludeTable, nil)
}

// dropAllObjectsFenced checks lock ownership before every DROP statement so a
// holder whose lease expired mid-Fresh halts immediately instead of continuing
// destructive drops (R-01).
func (SQLiteDialect) dropAllObjectsFenced(ctx context.Context, conn *sql.Conn, excludeTable string, lock LockHandle) (retErr error) {
	var prevFK int64
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&prevFK); err != nil {
		return fmt.Errorf("migrate: read sqlite foreign_keys setting: %w", err)
	}
	if prevFK != 0 {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return fmt.Errorf("migrate: disable sqlite foreign keys: %w", err)
		}
		defer func() {
			restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if _, err := conn.ExecContext(restoreCtx, `PRAGMA foreign_keys = ON`); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("%w: sqlite foreign_keys=%d: %w", ErrForeignKeyRestoreFailed, prevFK, err))
				return
			}
			var restoredFK int64
			if err := conn.QueryRowContext(restoreCtx, `PRAGMA foreign_keys`).Scan(&restoredFK); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("%w: verify sqlite foreign_keys=%d: %w", ErrForeignKeyRestoreFailed, prevFK, err))
				return
			}
			if restoredFK != prevFK {
				retErr = errors.Join(retErr, fmt.Errorf("%w: sqlite foreign_keys expected %d, got %d", ErrForeignKeyRestoreFailed, prevFK, restoredFK))
			}
		}()
	}

	lockTable := ""
	if excludeTable != "" {
		lockTable = excludeTable + "_lock"
	}

	views, err := queryStrings(ctx, conn, `SELECT name FROM sqlite_master WHERE type = 'view' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return fmt.Errorf("migrate: list sqlite views: %w", err)
	}
	for _, v := range views {
		if err := verifyLockHandle(ctx, lock); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `DROP VIEW IF EXISTS `+quoteDouble(v)); err != nil {
			return fmt.Errorf("migrate: drop sqlite view %q: %w", v, err)
		}
	}

	tables, err := queryStrings(ctx, conn, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return fmt.Errorf("migrate: list sqlite tables: %w", err)
	}
	for _, tbl := range tables {
		if lockTable != "" && tbl == lockTable {
			continue
		}
		if err := verifyLockHandle(ctx, lock); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `DROP TABLE IF EXISTS `+quoteDouble(tbl)); err != nil {
			return fmt.Errorf("migrate: drop sqlite table %q: %w", tbl, err)
		}
	}
	return nil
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

// AcquireLock acquires a MySQL named lock scoped to (DATABASE(), table) so
// independent databases on the same server do not contend (MIG-05.02).
func (MySQLDialect) AcquireLock(ctx context.Context, conn *sql.Conn, table string) (func(context.Context) error, error) {
	var dbName string
	if err := conn.QueryRowContext(ctx, `SELECT COALESCE(DATABASE(), '')`).Scan(&dbName); err != nil {
		return nil, fmt.Errorf("migrate: inspect mysql database for lock: %w", err)
	}
	lockName := mysqlLockName(dbName, table)
	var acquired sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK(?, 30)`, lockName).Scan(&acquired); err != nil {
		return nil, fmt.Errorf("migrate: acquire mysql lock %q: %w", lockName, err)
	}
	if !acquired.Valid || acquired.Int64 != 1 {
		return nil, fmt.Errorf("migrate: timed out or failed acquiring mysql lock %q", lockName)
	}
	return func(unlockCtx context.Context) error {
		var released sql.NullInt64
		if err := conn.QueryRowContext(unlockCtx, `SELECT RELEASE_LOCK(?)`, lockName).Scan(&released); err != nil {
			return fmt.Errorf("migrate: release mysql lock %q: %w", lockName, err)
		}
		if !released.Valid || released.Int64 != 1 {
			return fmt.Errorf("migrate: mysql lock %q was not held or could not be released", lockName)
		}
		return nil
	}, nil
}

// DropAllObjects drops all views and base tables in the current MySQL database.
// It reads and restores the prior @@SESSION.foreign_key_checks value using a
// named return, a bounded non-canceled context (context.WithoutCancel + 5s
// timeout), and post-restore read verification. If restoration or verification
// fails, ErrForeignKeyRestoreFailed is joined into retErr and
// Runner.withLockedConn discards the physical connection via conn.Raw returning
// driver.ErrBadConn.
func (MySQLDialect) DropAllObjects(ctx context.Context, conn *sql.Conn, _ string) (retErr error) {
	var prevFK int64
	if err := conn.QueryRowContext(ctx, `SELECT @@SESSION.foreign_key_checks`).Scan(&prevFK); err != nil {
		return fmt.Errorf("migrate: read mysql foreign_key_checks setting: %w", err)
	}
	if prevFK != 0 {
		if _, err := conn.ExecContext(ctx, `SET FOREIGN_KEY_CHECKS = 0`); err != nil {
			return fmt.Errorf("migrate: disable mysql foreign key checks: %w", err)
		}
		defer func() {
			restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if _, err := conn.ExecContext(restoreCtx, `SET FOREIGN_KEY_CHECKS = 1`); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("%w: mysql foreign_key_checks=%d: %w", ErrForeignKeyRestoreFailed, prevFK, err))
				return
			}
			var restoredFK int64
			if err := conn.QueryRowContext(restoreCtx, `SELECT @@SESSION.foreign_key_checks`).Scan(&restoredFK); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("%w: verify mysql foreign_key_checks=%d: %w", ErrForeignKeyRestoreFailed, prevFK, err))
				return
			}
			if restoredFK != prevFK {
				retErr = errors.Join(retErr, fmt.Errorf("%w: mysql foreign_key_checks expected %d, got %d", ErrForeignKeyRestoreFailed, prevFK, restoredFK))
			}
		}()
	}

	views, err := queryStrings(ctx, conn, `SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'VIEW'`)
	if err != nil {
		return fmt.Errorf("migrate: list mysql views: %w", err)
	}
	for _, v := range views {
		if _, err := conn.ExecContext(ctx, `DROP VIEW IF EXISTS `+quoteBacktick(v)); err != nil {
			return fmt.Errorf("migrate: drop mysql view %q: %w", v, err)
		}
	}

	tables, err := queryStrings(ctx, conn, `SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'`)
	if err != nil {
		return fmt.Errorf("migrate: list mysql tables: %w", err)
	}
	for _, tbl := range tables {
		if _, err := conn.ExecContext(ctx, `DROP TABLE IF EXISTS `+quoteBacktick(tbl)); err != nil {
			return fmt.Errorf("migrate: drop mysql table %q: %w", tbl, err)
		}
	}
	return nil
}

func mysqlLockName(dbName, table string) string {
	// MySQL GET_LOCK names are limited to 64 characters.
	name := "velsu_migrate_" + dbName + "_" + table
	if dbName == "" {
		name = "velsu_migrate_" + table
	}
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
