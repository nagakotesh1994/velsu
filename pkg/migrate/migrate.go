// Package migrate provides a zero-dependency, Laravel-inspired SQL and Go
// database migration engine built on Go's standard database/sql and io/fs.
package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// MigrationFunc executes a Go-defined schema or data migration against exec.
// It receives the active *sql.Tx (or *sql.Conn when NoTransaction is set).
type MigrationFunc func(ctx context.Context, exec Execer) error

// Execer is satisfied by both *sql.Tx and *sql.Conn.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Migration represents either a parsed SQL migration file or a typed Go migration.
type Migration struct {
	Version       string
	Name          string
	UpSQL         string
	DownSQL       string
	UpFunc        MigrationFunc
	DownFunc      MigrationFunc
	HasDown       bool
	NoTransaction bool
	Checksum      string
}

// State represents the status of a migration relative to the database.
type State string

const (
	StateRan      State = "ran"
	StatePending  State = "pending"
	StateModified State = "modified"
	StateMissing  State = "missing"
)

// StatusEntry describes a single migration's current state.
type StatusEntry struct {
	Version   string
	Name      string
	Batch     int
	State     State
	AppliedAt time.Time
}

// AppliedRecord is a row stored in the schema tracking table.
type AppliedRecord struct {
	Version   string
	Name      string
	Batch     int
	Checksum  string
	AppliedAt time.Time
}

// SeedFunc is an optional callback invoked after migrate / migrate:fresh when requested.
type SeedFunc func(ctx context.Context, db *sql.DB) error

// UpOptions controls execution of Runner.Up.
type UpOptions struct {
	DryRun bool
	Seed   bool
}

// RollbackOptions controls execution of Runner.Rollback.
type RollbackOptions struct {
	// Step reverts exactly Step migrations in reverse order when > 0.
	// When 0, the entire latest batch is reverted.
	Step   int
	DryRun bool
}

// FreshOptions controls execution of Runner.Fresh.
type FreshOptions struct {
	Force            bool
	AllowDestructive bool
	Seed             bool
}

// Action describes a migration executed (or planned during DryRun).
type Action struct {
	Version   string
	Name      string
	Batch     int
	Direction string // "up" or "down"
	DryRun    bool
}

// Runner executes, tracks, inspects, and rolls back migrations against a *sql.DB.
type Runner struct {
	db                    *sql.DB
	dialect               Dialect
	table                 string
	env                   string
	allowModifiedChecksum bool
	logger                *slog.Logger
	seed                  SeedFunc
	migrations            []Migration
	now                   func() time.Time
}

// Option configures a Runner created by New.
type Option func(*Runner) error

// WithTable sets the schema tracking table name (default: velsu_migrations).
func WithTable(name string) Option {
	return func(r *Runner) error {
		if err := ValidateTableName(name); err != nil {
			return err
		}
		r.table = name
		return nil
	}
}

// WithEnv sets the application environment (e.g. "production", "development").
func WithEnv(env string) Option {
	return func(r *Runner) error {
		r.env = strings.ToLower(strings.TrimSpace(env))
		return nil
	}
}

// WithLogger sets the structured logger used by Runner.
func WithLogger(logger *slog.Logger) Option {
	return func(r *Runner) error {
		if logger != nil {
			r.logger = logger
		}
		return nil
	}
}

// WithAllowModifiedChecksum disables hard failure when an already-applied
// migration's SHA-256 checksum no longer matches the stored digest.
func WithAllowModifiedChecksum(allow bool) Option {
	return func(r *Runner) error {
		r.allowModifiedChecksum = allow
		return nil
	}
}

// WithSeed wires an optional SeedFunc invoked when UpOptions.Seed or
// FreshOptions.Seed is true.
func WithSeed(fn SeedFunc) Option {
	return func(r *Runner) error {
		r.seed = fn
		return nil
	}
}

// WithClock overrides the clock used for applied_at timestamps (useful in tests).
func WithClock(now func() time.Time) Option {
	return func(r *Runner) error {
		if now != nil {
			r.now = now
		}
		return nil
	}
}

// New creates a Runner for db using dialect. Pass SQL migrations via LoadFS or
// Go migrations via Register.
func New(db *sql.DB, dialect Dialect, opts ...Option) (*Runner, error) {
	if db == nil {
		return nil, errors.New("migrate: nil *sql.DB")
	}
	if dialect == nil {
		return nil, errors.New("migrate: nil Dialect")
	}

	r := &Runner{
		db:      db,
		dialect: dialect,
		table:   DefaultTable,
		logger:  slog.Default(),
		now:     func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(r); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// LoadFromFS loads *.sql migrations from dir inside fsys and registers them on r.
func (r *Runner) LoadFromFS(fsys fs.FS, dir string) error {
	migs, err := LoadFS(fsys, dir)
	if err != nil {
		return err
	}
	for _, m := range migs {
		if err := r.Register(m); err != nil {
			return err
		}
	}
	return nil
}

// Register adds a SQL or Go Migration to r, rejecting duplicate versions and
// invalid identifiers.
func (r *Runner) Register(m Migration) error {
	if _, err := time.Parse(timestampLayout, m.Version); err != nil {
		return fmt.Errorf("migrate: invalid version %q: %w", m.Version, err)
	}
	if err := ValidateSlug(m.Name); err != nil {
		return err
	}
	if m.UpSQL == "" && m.UpFunc == nil {
		return fmt.Errorf("migrate: migration %s_%s has neither UpSQL nor UpFunc", m.Version, m.Name)
	}
	if m.Checksum == "" {
		if m.UpSQL != "" {
			m.Checksum = ChecksumString(m.UpSQL)
		} else {
			m.Checksum = ChecksumString("go:" + m.Version + "_" + m.Name)
		}
	}
	if m.DownSQL != "" || m.DownFunc != nil {
		m.HasDown = true
	}

	for _, existing := range r.migrations {
		if existing.Version == m.Version {
			return fmt.Errorf("migrate: duplicate migration version %q (%s and %s)", m.Version, existing.Name, m.Name)
		}
	}

	r.migrations = append(r.migrations, m)
	sort.Slice(r.migrations, func(i, j int) bool {
		return r.migrations[i].Version < r.migrations[j].Version
	})
	return nil
}

// withLockedConn acquires a dedicated *sql.Conn and dialect advisory lock,
// guarantees unlock and conn.Close run via defer on that exact same connection,
// joins any unlock/close error without masking the original callback error, and
// discards the physical connection via driver.ErrBadConn if foreign-key
// restoration OR advisory unlock failed (MIG-03, MIG-05.01).
func (r *Runner) withLockedConn(ctx context.Context, fn func(conn *sql.Conn, lock LockHandle) error) (retErr error) {
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migrate: acquire database connection: %w", err)
	}
	var discardConn bool
	defer func() {
		if discardConn || errors.Is(retErr, ErrForeignKeyRestoreFailed) {
			// Force database/sql to discard the physical connection rather than
			// returning a tainted (FK checks off or still-locked) session to the pool.
			_ = conn.Raw(func(any) error {
				return driver.ErrBadConn
			})
		}
		if closeErr := conn.Close(); closeErr != nil && !errors.Is(closeErr, driver.ErrBadConn) {
			retErr = errors.Join(retErr, fmt.Errorf("migrate: close database connection: %w", closeErr))
		}
	}()

	var (
		handle  LockHandle
		release func(context.Context) error
	)
	if owner, ok := r.dialect.(LockOwner); ok {
		handle, err = owner.AcquireManagedLock(ctx, conn, r.table)
		if err != nil {
			return err
		}
		release = handle.Release
	} else {
		release, err = r.dialect.AcquireLock(ctx, conn, r.table)
		if err != nil {
			return err
		}
	}
	defer func() {
		// Use a fresh context with timeout so unlock still runs if ctx was canceled.
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if unlockErr := release(unlockCtx); unlockErr != nil {
			discardConn = true
			retErr = errors.Join(retErr, unlockErr)
		}
	}()

	return fn(conn, handle)
}

func verifyLockHandle(ctx context.Context, lock LockHandle) error {
	if lock == nil {
		return nil
	}
	return lock.VerifyAndRenew(ctx)
}

func verifyLockInTx(ctx context.Context, tx *sql.Tx, lock LockHandle) error {
	if lock == nil {
		return nil
	}
	if sq, ok := lock.(*sqliteLockHandle); ok {
		return sq.verifyAndRenewExec(ctx, tx)
	}
	return lock.VerifyAndRenew(ctx)
}

func (r *Runner) ensureTable(ctx context.Context, conn *sql.Conn) error {
	if _, err := conn.ExecContext(ctx, r.dialect.CreateTableSQL(r.table)); err != nil {
		return fmt.Errorf("migrate: ensure tracking table %q: %w", r.table, err)
	}
	return nil
}

func (r *Runner) fetchApplied(ctx context.Context, conn *sql.Conn) ([]AppliedRecord, error) {
	rows, err := conn.QueryContext(ctx, r.dialect.SelectAppliedSQL(r.table))
	if err != nil {
		return nil, fmt.Errorf("migrate: query applied migrations: %w", err)
	}
	defer rows.Close()

	var applied []AppliedRecord
	for rows.Next() {
		var (
			rec AppliedRecord
			raw any
		)
		if err := rows.Scan(&rec.Version, &rec.Name, &rec.Batch, &rec.Checksum, &raw); err != nil {
			return nil, fmt.Errorf("migrate: scan applied migration: %w", err)
		}
		rec.Checksum = strings.TrimSpace(rec.Checksum)
		rec.AppliedAt = parseAppliedTime(raw)
		applied = append(applied, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("migrate: iterate applied migrations: %w", err)
	}
	return applied, nil
}

func parseAppliedTime(raw any) time.Time {
	switch v := raw.(type) {
	case time.Time:
		return v.UTC()
	case string:
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999-07:00", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, v); err == nil {
				return t.UTC()
			}
		}
	case []byte:
		return parseAppliedTime(string(v))
	}
	return time.Time{}
}

// Up runs all pending migrations in ascending version order under a new batch number.
// DryRun is strictly read-only: it acquires a plain connection without creating or
// mutating any migration lock table (R-03).
// When Seed is true (and not DryRun), Seed executes inside the same migration
// lock scope (requiring MaxOpenConns != 1 to avoid pool deadlock, R-01).
func (r *Runner) Up(ctx context.Context, opts UpOptions) ([]Action, error) {
	if opts.DryRun {
		conn, err := r.db.Conn(ctx)
		if err != nil {
			return nil, fmt.Errorf("migrate: acquire database connection for dry-run: %w", err)
		}
		defer func() {
			if closeErr := conn.Close(); closeErr != nil {
				r.logger.ErrorContext(ctx, "failed to close dry-run connection", slog.Any("error", closeErr))
			}
		}()
		return r.upLocked(ctx, conn, nil, opts)
	}

	if opts.Seed && r.seed != nil && r.db.Stats().MaxOpenConnections == 1 {
		return nil, errors.New("migrate: cannot run Up with Seed on a pool limited to MaxOpenConns(1); configure MaxOpenConns >= 2 so seed can execute while the migration lock is held")
	}

	var actions []Action
	err := r.withLockedConn(ctx, func(conn *sql.Conn, lock LockHandle) error {
		var upErr error
		actions, upErr = r.upLocked(ctx, conn, lock, opts)
		if upErr != nil {
			return upErr
		}
		if opts.Seed && r.seed != nil {
			if err := verifyLockHandle(ctx, lock); err != nil {
				return err
			}
			if err := r.seed(ctx, r.db); err != nil {
				return fmt.Errorf("migrate: seed failed: %w", err)
			}
			if err := verifyLockHandle(ctx, lock); err != nil {
				return err
			}
		}
		return nil
	})
	return actions, err
}

// upLocked executes pending migrations on conn while the caller holds the
// migration exclusivity lock on that same connection.
func (r *Runner) upLocked(ctx context.Context, conn *sql.Conn, lock LockHandle, opts UpOptions) ([]Action, error) {
	var actions []Action
	if !opts.DryRun {
		if err := verifyLockHandle(ctx, lock); err != nil {
			return nil, err
		}
		if err := r.ensureTable(ctx, conn); err != nil {
			return nil, err
		}
	}

	applied, err := r.fetchAppliedOrEmpty(ctx, conn, opts.DryRun)
	if err != nil {
		return nil, err
	}

	appliedByVer := make(map[string]AppliedRecord, len(applied))
	maxBatch := 0
	for _, rec := range applied {
		appliedByVer[rec.Version] = rec
		if rec.Batch > maxBatch {
			maxBatch = rec.Batch
		}
	}

	if err := r.checkChecksums(appliedByVer); err != nil {
		return nil, err
	}

	nextBatch := maxBatch + 1
	for _, m := range r.migrations {
		if _, ok := appliedByVer[m.Version]; ok {
			continue
		}

		action := Action{
			Version:   m.Version,
			Name:      m.Name,
			Batch:     nextBatch,
			Direction: "up",
			DryRun:    opts.DryRun,
		}

		if opts.DryRun {
			actions = append(actions, action)
			continue
		}

		if err := verifyLockHandle(ctx, lock); err != nil {
			return actions, err
		}

		if !r.dialect.SupportsTransactionalDDL() && !m.NoTransaction {
			r.logger.WarnContext(ctx, "dialect implicitly commits DDL; partial failures may require manual recovery",
				slog.String("dialect", r.dialect.Name()),
				slog.String("version", m.Version),
				slog.String("name", m.Name),
			)
		}
		if m.NoTransaction {
			r.logger.WarnContext(ctx, "running migration outside transaction (NoTransaction); ensure statements are idempotent",
				slog.String("version", m.Version),
				slog.String("name", m.Name),
			)
		}

		if err := r.execUp(ctx, conn, lock, m, nextBatch); err != nil {
			return actions, err
		}
		actions = append(actions, action)
	}
	return actions, nil
}

func (r *Runner) fetchAppliedOrEmpty(ctx context.Context, conn *sql.Conn, dryRun bool) ([]AppliedRecord, error) {
	if dryRun {
		rows, err := conn.QueryContext(ctx, r.dialect.SelectAppliedSQL(r.table))
		if err != nil {
			// Only treat an actual missing tracking table as empty history (MIG-04).
			// Permission denied, connection failures, cancellations, etc. must propagate.
			if isMissingTableError(r.dialect.Name(), err) {
				return nil, nil
			}
			return nil, fmt.Errorf("migrate: query applied migrations: %w", err)
		}
		defer rows.Close()
		var applied []AppliedRecord
		for rows.Next() {
			var (
				rec AppliedRecord
				raw any
			)
			if err := rows.Scan(&rec.Version, &rec.Name, &rec.Batch, &rec.Checksum, &raw); err != nil {
				return nil, fmt.Errorf("migrate: scan applied migration: %w", err)
			}
			rec.Checksum = strings.TrimSpace(rec.Checksum)
			rec.AppliedAt = parseAppliedTime(raw)
			applied = append(applied, rec)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return applied, nil
	}
	return r.fetchApplied(ctx, conn)
}

func isMissingTableError(dialectName string, err error) bool {
	if err == nil {
		return false
	}
	// Check structured SQLSTATE when exposed by a driver (e.g. pgx / lib/pq).
	type sqlStateErr interface {
		SQLState() string
	}
	var st sqlStateErr
	if errors.As(err, &st) && st.SQLState() == "42P01" {
		return true
	}
	msg := strings.ToLower(err.Error())
	switch dialectName {
	case "sqlite":
		return strings.Contains(msg, "no such table")
	case "postgres":
		return strings.Contains(msg, "42p01") || (strings.Contains(msg, "relation ") && strings.Contains(msg, "does not exist"))
	case "mysql":
		return strings.Contains(msg, "error 1146") || (strings.Contains(msg, "table ") && strings.Contains(msg, "doesn't exist"))
	default:
		return strings.Contains(msg, "no such table")
	}
}

func (r *Runner) checkChecksums(applied map[string]AppliedRecord) error {
	if r.allowModifiedChecksum {
		return nil
	}
	for _, m := range r.migrations {
		rec, ok := applied[m.Version]
		if !ok {
			continue
		}
		if rec.Checksum != m.Checksum {
			return fmt.Errorf("migrate: checksum mismatch for applied migration %s_%s (status: modified; stored=%s current=%s)",
				m.Version, m.Name, rec.Checksum, m.Checksum)
		}
	}
	return nil
}

func (r *Runner) execUp(ctx context.Context, conn *sql.Conn, lock LockHandle, m Migration, batch int) error {
	appliedAt := r.now().UTC()
	var tsArg any = appliedAt
	if r.dialect.Name() == "sqlite" {
		tsArg = appliedAt.Format(time.RFC3339Nano)
	}

	useTx := !m.NoTransaction && r.dialect.SupportsTransactionalDDL()
	if !useTx {
		if err := runMigrationCode(ctx, conn, m, true); err != nil {
			return fmt.Errorf("migrate: apply %s_%s failed (NoTransaction): %w", m.Version, m.Name, err)
		}
		if err := verifyLockHandle(ctx, lock); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, r.dialect.InsertAppliedSQL(r.table), m.Version, m.Name, batch, m.Checksum, tsArg); err != nil {
			return fmt.Errorf("migrate: record %s_%s failed: %w", m.Version, m.Name, err)
		}
		return nil
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migrate: begin transaction for %s_%s: %w", m.Version, m.Name, err)
	}
	if err := runMigrationCode(ctx, tx, m, true); err != nil {
		rbErr := tx.Rollback()
		return errors.Join(fmt.Errorf("migrate: apply %s_%s failed: %w", m.Version, m.Name, err), rbErr)
	}
	if err := verifyLockInTx(ctx, tx, lock); err != nil {
		rbErr := tx.Rollback()
		return errors.Join(err, rbErr)
	}
	if _, err := tx.ExecContext(ctx, r.dialect.InsertAppliedSQL(r.table), m.Version, m.Name, batch, m.Checksum, tsArg); err != nil {
		rbErr := tx.Rollback()
		return errors.Join(fmt.Errorf("migrate: record %s_%s failed: %w", m.Version, m.Name, err), rbErr)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate: commit %s_%s: %w", m.Version, m.Name, err)
	}
	return nil
}

// Status compares registered migrations against applied rows in the tracking table.
func (r *Runner) Status(ctx context.Context) ([]StatusEntry, error) {
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate: acquire connection for status: %w", err)
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			r.logger.ErrorContext(ctx, "failed to close status connection", slog.Any("error", closeErr))
		}
	}()

	applied, err := r.fetchAppliedOrEmpty(ctx, conn, true)
	if err != nil {
		return nil, err
	}
	appliedByVer := make(map[string]AppliedRecord, len(applied))
	for _, rec := range applied {
		appliedByVer[rec.Version] = rec
	}

	regByVer := make(map[string]Migration, len(r.migrations))
	var entries []StatusEntry
	for _, m := range r.migrations {
		regByVer[m.Version] = m
		rec, ok := appliedByVer[m.Version]
		if !ok {
			entries = append(entries, StatusEntry{
				Version: m.Version,
				Name:    m.Name,
				State:   StatePending,
			})
			continue
		}
		state := StateRan
		if rec.Checksum != m.Checksum {
			state = StateModified
		}
		entries = append(entries, StatusEntry{
			Version:   m.Version,
			Name:      m.Name,
			Batch:     rec.Batch,
			State:     state,
			AppliedAt: rec.AppliedAt,
		})
	}

	for _, rec := range applied {
		if _, ok := regByVer[rec.Version]; !ok {
			entries = append(entries, StatusEntry{
				Version:   rec.Version,
				Name:      rec.Name,
				Batch:     rec.Batch,
				State:     StateMissing,
				AppliedAt: rec.AppliedAt,
			})
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Version < entries[j].Version
	})
	return entries, nil
}

// Rollback reverts either the latest batch (opts.Step == 0) or exactly
// opts.Step applied migrations in reverse version order.
// DryRun is strictly read-only and does not create or mutate any lock table (R-03).
func (r *Runner) Rollback(ctx context.Context, opts RollbackOptions) ([]Action, error) {
	if opts.Step < 0 {
		return nil, fmt.Errorf("migrate: rollback step must be >= 0, got %d", opts.Step)
	}

	if opts.DryRun {
		conn, err := r.db.Conn(ctx)
		if err != nil {
			return nil, fmt.Errorf("migrate: acquire database connection for rollback dry-run: %w", err)
		}
		defer func() {
			if closeErr := conn.Close(); closeErr != nil {
				r.logger.ErrorContext(ctx, "failed to close rollback dry-run connection", slog.Any("error", closeErr))
			}
		}()
		return r.rollbackLocked(ctx, conn, nil, opts)
	}

	var actions []Action
	err := r.withLockedConn(ctx, func(conn *sql.Conn, lock LockHandle) error {
		var rbErr error
		actions, rbErr = r.rollbackLocked(ctx, conn, lock, opts)
		return rbErr
	})
	return actions, err
}

func (r *Runner) rollbackLocked(ctx context.Context, conn *sql.Conn, lock LockHandle, opts RollbackOptions) ([]Action, error) {
	var actions []Action
	if !opts.DryRun {
		if err := verifyLockHandle(ctx, lock); err != nil {
			return nil, err
		}
		if err := r.ensureTable(ctx, conn); err != nil {
			return nil, err
		}
	}

	applied, err := r.fetchAppliedOrEmpty(ctx, conn, opts.DryRun)
	if err != nil {
		return nil, err
	}
	if len(applied) == 0 {
		return nil, nil
	}

	regByVer := make(map[string]Migration, len(r.migrations))
	for _, m := range r.migrations {
		regByVer[m.Version] = m
	}

	// Determine target records in reverse order.
	var targets []AppliedRecord
	if opts.Step > 0 {
		for i := len(applied) - 1; i >= 0 && len(targets) < opts.Step; i-- {
			targets = append(targets, applied[i])
		}
	} else {
		maxBatch := 0
		for _, rec := range applied {
			if rec.Batch > maxBatch {
				maxBatch = rec.Batch
			}
		}
		for i := len(applied) - 1; i >= 0; i-- {
			if applied[i].Batch == maxBatch {
				targets = append(targets, applied[i])
			}
		}
	}

	// Pre-validate all targets before executing any destructive rollback.
	for _, rec := range targets {
		m, ok := regByVer[rec.Version]
		if !ok {
			return nil, fmt.Errorf("migrate: cannot rollback %s_%s: migration source is missing", rec.Version, rec.Name)
		}
		if !m.HasDown {
			return nil, fmt.Errorf("migrate: cannot rollback %s_%s: migration is forward-only (no Down section)", rec.Version, rec.Name)
		}
	}

	for _, rec := range targets {
		m := regByVer[rec.Version]
		action := Action{
			Version:   m.Version,
			Name:      m.Name,
			Batch:     rec.Batch,
			Direction: "down",
			DryRun:    opts.DryRun,
		}
		if opts.DryRun {
			actions = append(actions, action)
			continue
		}

		if err := verifyLockHandle(ctx, lock); err != nil {
			return actions, err
		}
		if err := r.execDown(ctx, conn, lock, m); err != nil {
			return actions, err
		}
		actions = append(actions, action)
	}
	return actions, nil
}

func (r *Runner) execDown(ctx context.Context, conn *sql.Conn, lock LockHandle, m Migration) error {
	useTx := !m.NoTransaction && r.dialect.SupportsTransactionalDDL()
	if !useTx {
		if err := runMigrationCode(ctx, conn, m, false); err != nil {
			return fmt.Errorf("migrate: rollback %s_%s failed (NoTransaction): %w", m.Version, m.Name, err)
		}
		if err := verifyLockHandle(ctx, lock); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, r.dialect.DeleteAppliedSQL(r.table), m.Version); err != nil {
			return fmt.Errorf("migrate: delete tracking record %s_%s failed: %w", m.Version, m.Name, err)
		}
		return nil
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migrate: begin rollback transaction for %s_%s: %w", m.Version, m.Name, err)
	}
	if err := runMigrationCode(ctx, tx, m, false); err != nil {
		rbErr := tx.Rollback()
		return errors.Join(fmt.Errorf("migrate: rollback %s_%s failed: %w", m.Version, m.Name, err), rbErr)
	}
	if err := verifyLockInTx(ctx, tx, lock); err != nil {
		rbErr := tx.Rollback()
		return errors.Join(err, rbErr)
	}
	if _, err := tx.ExecContext(ctx, r.dialect.DeleteAppliedSQL(r.table), m.Version); err != nil {
		rbErr := tx.Rollback()
		return errors.Join(fmt.Errorf("migrate: delete tracking record %s_%s failed: %w", m.Version, m.Name, err), rbErr)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate: commit rollback %s_%s: %w", m.Version, m.Name, err)
	}
	return nil
}

// Fresh drops all user tables and views using the configured dialect and re-runs
// Up from scratch (plus optional Seed) while holding a single migration lock
// continuously across drop, tracking-table recreation, pending Up execution,
// and seeding. When Env == "production", both Force and AllowDestructive must
// be true or Fresh refuses to execute.
//
// Note: Because SeedFunc receives *sql.DB while Fresh holds a dedicated *sql.Conn
// under lock, pools configured with SetMaxOpenConns(1) cannot run Seed inside
// Fresh without deadlocking and are rejected with an explicit error.
func (r *Runner) Fresh(ctx context.Context, opts FreshOptions) ([]Action, error) {
	if r.env == "production" && (!opts.Force || !opts.AllowDestructive) {
		return nil, errors.New("migrate: refusing to run Fresh in production without both Force and AllowDestructive flags")
	}
	if opts.Seed && r.seed != nil && r.db.Stats().MaxOpenConnections == 1 {
		return nil, errors.New("migrate: cannot run Fresh with Seed on a pool limited to MaxOpenConns(1); configure MaxOpenConns >= 2 so seed can execute while the migration lock is held")
	}

	var actions []Action
	err := r.withLockedConn(ctx, func(conn *sql.Conn, lock LockHandle) error {
		if err := verifyLockHandle(ctx, lock); err != nil {
			return err
		}
		if sq, ok := r.dialect.(SQLiteDialect); ok {
			if err := sq.dropAllObjectsFenced(ctx, conn, r.table, lock); err != nil {
				return err
			}
		} else {
			if err := r.dialect.DropAllObjects(ctx, conn, r.table); err != nil {
				return err
			}
		}
		if err := verifyLockHandle(ctx, lock); err != nil {
			return err
		}
		var upErr error
		actions, upErr = r.upLocked(ctx, conn, lock, UpOptions{DryRun: false})
		if upErr != nil {
			return upErr
		}
		if opts.Seed && r.seed != nil {
			if err := verifyLockHandle(ctx, lock); err != nil {
				return err
			}
			if err := r.seed(ctx, r.db); err != nil {
				return fmt.Errorf("migrate: seed failed: %w", err)
			}
			if err := verifyLockHandle(ctx, lock); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return actions, err
	}
	return actions, nil
}

func runMigrationCode(ctx context.Context, exec Execer, m Migration, up bool) error {
	if up {
		if m.UpFunc != nil {
			return m.UpFunc(ctx, exec)
		}
		_, err := exec.ExecContext(ctx, m.UpSQL)
		return err
	}
	if m.DownFunc != nil {
		return m.DownFunc(ctx, exec)
	}
	_, err := exec.ExecContext(ctx, m.DownSQL)
	return err
}

// GenerateMigrationFile creates a UTC-timestamped SQL or Go migration file inside
// dir. It strictly rejects path traversal, slashes, and invalid slug names.
func GenerateMigrationFile(dir, name, format string, now time.Time) (string, error) {
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return "", fmt.Errorf("migrate: invalid migration name %q (path traversal is not allowed)", name)
	}
	slug := strings.TrimSpace(name)
	if err := ValidateSlug(slug); err != nil {
		return "", err
	}

	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "sql"
	}
	if format != "sql" && format != "go" {
		return "", fmt.Errorf("migrate: unsupported migration format %q (expected sql or go)", format)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("migrate: create migrations directory %q: %w", dir, err)
	}

	version := now.UTC().Format(timestampLayout)
	filename := fmt.Sprintf("%s_%s.%s", version, slug, format)
	fullPath := filepath.Join(dir, filename)

	var content string
	if format == "sql" {
		content = fmt.Sprintf(`-- +velsu Up
-- Write forward migration SQL here.

-- +velsu Down
-- Write rollback SQL here (remove this section for a forward-only migration).
`)
	} else {
		content = fmt.Sprintf(`package migrations

import (
	"context"

	"github.com/nagakotesh1994/velsu/pkg/migrate"
)

func init() {
	// Register this migration on your migrate.Runner during startup.
	_ = migrate.Migration{
		Version: %q,
		Name:    %q,
		UpFunc: func(ctx context.Context, exec migrate.Execer) error {
			// Write forward migration logic here.
			return nil
		},
		DownFunc: func(ctx context.Context, exec migrate.Execer) error {
			// Write rollback logic here.
			return nil
		},
	}
}
`, version, slug)
	}

	f, err := os.OpenFile(fullPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", fmt.Errorf("migrate: create migration file %q: %w", fullPath, err)
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("migrate: write migration file %q: %w", fullPath, err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("migrate: close migration file %q: %w", fullPath, err)
	}
	return fullPath, nil
}
