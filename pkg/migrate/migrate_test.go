package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

// ---------- Recording stub database/sql/driver ----------

type recordedOp struct {
	connID int64
	op     string
	query  string
	args   []any
}

type stubDB struct {
	mu           sync.Mutex
	nextConnID   atomic.Int64
	ops          []recordedOp
	applied      []AppliedRecord
	failOnSubstr string
	failUnlock   bool
}

func (s *stubDB) record(connID int64, op, query string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ops = append(s.ops, recordedOp{connID: connID, op: op, query: query, args: args})
}

func (s *stubDB) snapshotOps() []recordedOp {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]recordedOp, len(s.ops))
	copy(cp, s.ops)
	return cp
}

type stubConnector struct{ state *stubDB }

func (c *stubConnector) Connect(context.Context) (driver.Conn, error) {
	return &stubConn{state: c.state, id: c.state.nextConnID.Add(1)}, nil
}
func (c *stubConnector) Driver() driver.Driver { return stubDriver{state: c.state} }

type stubDriver struct{ state *stubDB }

func (d stubDriver) Open(string) (driver.Conn, error) {
	return &stubConn{state: d.state, id: d.state.nextConnID.Add(1)}, nil
}

type stubConn struct {
	state *stubDB
	id    int64
	inTx  bool
}

func (c *stubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *stubConn) Close() error                        { return nil }
func (c *stubConn) Begin() (driver.Tx, error)           { return c.BeginTx(context.Background(), driver.TxOptions{}) }

func (c *stubConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	c.inTx = true
	c.state.record(c.id, "BEGIN", "")
	return &stubTx{conn: c}, nil
}

func (c *stubConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	rawArgs := make([]any, len(args))
	for i, a := range args {
		rawArgs[i] = a.Value
	}
	c.state.record(c.id, "EXEC", query, rawArgs...)

	if c.state.failUnlock && (strings.Contains(query, "pg_advisory_unlock") || strings.Contains(query, "RELEASE_LOCK")) {
		return nil, errors.New("unlock connection hiccup")
	}
	if c.state.failOnSubstr != "" && strings.Contains(query, c.state.failOnSubstr) {
		return nil, errors.New("simulated SQL failure")
	}

	if strings.Contains(query, "INSERT INTO") && len(args) == 5 {
		c.state.mu.Lock()
		c.state.applied = append(c.state.applied, AppliedRecord{
			Version:   args[0].Value.(string),
			Name:      args[1].Value.(string),
			Batch:     int(args[2].Value.(int64)),
			Checksum:  args[3].Value.(string),
			AppliedAt: parseAppliedTime(args[4].Value),
		})
		c.state.mu.Unlock()
	}
	if strings.Contains(query, "DELETE FROM") && len(args) == 1 {
		ver := args[0].Value.(string)
		c.state.mu.Lock()
		filtered := c.state.applied[:0]
		for _, rec := range c.state.applied {
			if rec.Version != ver {
				filtered = append(filtered, rec)
			}
		}
		c.state.applied = filtered
		c.state.mu.Unlock()
	}
	return driver.RowsAffected(1), nil
}

func (c *stubConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.state.record(c.id, "QUERY", query)
	if strings.Contains(query, "GET_LOCK") {
		return &stubRows{cols: []string{"locked"}, rows: [][]driver.Value{{int64(1)}}}, nil
	}
	if strings.Contains(query, "SELECT version, name, batch, checksum, applied_at") {
		c.state.mu.Lock()
		rows := make([][]driver.Value, 0, len(c.state.applied))
		for _, rec := range c.state.applied {
			rows = append(rows, []driver.Value{rec.Version, rec.Name, int64(rec.Batch), rec.Checksum, rec.AppliedAt})
		}
		c.state.mu.Unlock()
		return &stubRows{cols: []string{"version", "name", "batch", "checksum", "applied_at"}, rows: rows}, nil
	}
	return &stubRows{cols: []string{"name"}}, nil
}

type stubTx struct{ conn *stubConn }

func (t *stubTx) Commit() error {
	t.conn.inTx = false
	t.conn.state.record(t.conn.id, "COMMIT", "")
	return nil
}

func (t *stubTx) Rollback() error {
	t.conn.inTx = false
	t.conn.state.record(t.conn.id, "ROLLBACK", "")
	return nil
}

type stubRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *stubRows) Columns() []string { return r.cols }
func (r *stubRows) Close() error      { return nil }
func (r *stubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func openStubDB() (*sql.DB, *stubDB) {
	state := &stubDB{}
	return sql.OpenDB(&stubConnector{state: state}), state
}

// ---------- Parser & validation tests ----------

func TestParseFilenameAndDuplicates(t *testing.T) {
	v, n, err := ParseFilename("20261231081500_create_users.sql")
	if err != nil || v != "20261231081500" || n != "create_users" {
		t.Fatalf("got (%q, %q, %v)", v, n, err)
	}

	invalid := []string{
		"create_users.sql",
		"20261231_short.sql",
		"20269999999999_bad_date.sql",
		"20261231081500_BadCase.sql",
		"20261231081500_has-dash.sql",
	}
	for _, f := range invalid {
		if _, _, err := ParseFilename(f); err == nil {
			t.Fatalf("expected error for invalid filename %q", f)
		}
	}

	dupFS := fstest.MapFS{
		"m/20261231081500_one.sql": {Data: []byte("-- +velsu Up\nSELECT 1;")},
		"m/20261231081500_two.sql": {Data: []byte("-- +velsu Up\nSELECT 2;")},
	}
	if _, err := LoadFS(dupFS, "m"); err == nil {
		t.Fatal("expected error for duplicate migration versions")
	}
}

func TestParseSQLDirectivesAndCRLFParity(t *testing.T) {
	lf := "-- +velsu Up\nCREATE TABLE t (id INT);\n-- +velsu Down\nDROP TABLE t;\n"
	crlf := strings.ReplaceAll(lf, "\n", "\r\n")

	m1, err := ParseSQL("20261231081500_create_t.sql", []byte(lf))
	if err != nil {
		t.Fatalf("ParseSQL LF: %v", err)
	}
	m2, err := ParseSQL("20261231081500_create_t.sql", []byte(crlf))
	if err != nil {
		t.Fatalf("ParseSQL CRLF: %v", err)
	}
	if m1.Checksum != m2.Checksum {
		t.Fatalf("CRLF checksum %q != LF checksum %q", m2.Checksum, m1.Checksum)
	}
	if !m1.HasDown || m1.NoTransaction {
		t.Fatalf("unexpected flags: %+v", m1)
	}

	// Forward-only + case-insensitive NoTransaction.
	fwd, err := ParseSQL("20261231081501_add_idx.sql", []byte("  -- +VELSU notransaction\n-- +Velsu up\nCREATE INDEX CONCURRENTLY idx ON t(id);"))
	if err != nil {
		t.Fatalf("ParseSQL forward-only: %v", err)
	}
	if fwd.HasDown || !fwd.NoTransaction {
		t.Fatalf("expected forward-only NoTransaction, got %+v", fwd)
	}

	// Missing Up must fail.
	if _, err := ParseSQL("20261231081502_bad.sql", []byte("-- +velsu Down\nDROP TABLE t;")); err == nil {
		t.Fatal("expected error when Up directive missing")
	}
}

func TestSplitStatementsDollarQuotesStringsComments(t *testing.T) {
	sqlText := `
-- comment with ; semicolon
CREATE TABLE a (x TEXT DEFAULT 'foo;bar');
/* block comment ; ignored */
CREATE FUNCTION f() RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1;
    PERFORM 2;
END;
$$;
SELECT $tag$semi;colon$tag$;
`
	stmts := SplitStatements(sqlText)
	if len(stmts) != 3 {
		t.Fatalf("expected 3 statements, got %d: %#v", len(stmts), stmts)
	}
}

// ---------- Locking, transaction, rollback, drift & safety tests ----------

func TestPostgresLockingSameConnDeferAndErrorPreservation(t *testing.T) {
	db, state := openStubDB()
	defer db.Close()
	state.failOnSubstr = "FAIL_HERE"
	state.failUnlock = true

	runner, err := New(db, PostgresDialect{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := runner.Register(Migration{
		Version: "20261231081500",
		Name:    "broken",
		UpSQL:   "FAIL_HERE;",
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	_, runErr := runner.Up(context.Background(), UpOptions{})
	if runErr == nil {
		t.Fatal("expected error from failing migration")
	}
	if !strings.Contains(runErr.Error(), "simulated SQL failure") || !strings.Contains(runErr.Error(), "unlock connection hiccup") {
		t.Fatalf("expected joined error preserving both migration and unlock errors, got: %v", runErr)
	}

	var lockConn, unlockConn int64
	sawRollback := false
	for _, op := range state.snapshotOps() {
		if strings.Contains(op.query, "pg_advisory_lock") {
			lockConn = op.connID
		}
		if strings.Contains(op.query, "pg_advisory_unlock") {
			unlockConn = op.connID
		}
		if op.op == "ROLLBACK" {
			sawRollback = true
		}
	}
	if lockConn == 0 || lockConn != unlockConn {
		t.Fatalf("lockConn (%d) and unlockConn (%d) must be the same non-zero *sql.Conn", lockConn, unlockConn)
	}
	if !sawRollback {
		t.Fatal("expected transactional migration failure to ROLLBACK")
	}
}

func TestNoTransactionRunsOutsideTx(t *testing.T) {
	db, state := openStubDB()
	defer db.Close()

	runner, err := New(db, PostgresDialect{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_ = runner.Register(Migration{
		Version:       "20261231081500",
		Name:          "concurrent_idx",
		UpSQL:         "CREATE INDEX CONCURRENTLY idx_a ON a(id);",
		NoTransaction: true,
	})

	if _, err := runner.Up(context.Background(), UpOptions{}); err != nil {
		t.Fatalf("Up: %v", err)
	}
	for _, op := range state.snapshotOps() {
		if op.op == "BEGIN" || op.op == "COMMIT" {
			t.Fatalf("NoTransaction migration must not run inside BEGIN/COMMIT; saw %+v", op)
		}
	}
}

func TestBatchingRollbackChecksumDriftAndDryRun(t *testing.T) {
	db, state := openStubDB()
	defer db.Close()

	now := time.Date(2026, 12, 31, 8, 15, 0, 0, time.UTC)
	runner, err := New(db, PostgresDialect{}, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	m1 := Migration{Version: "20261231081500", Name: "first", UpSQL: "CREATE TABLE t1 (id INT);", DownSQL: "DROP TABLE t1;"}
	m2 := Migration{Version: "20261231081501", Name: "second", UpSQL: "CREATE TABLE t2 (id INT);", DownSQL: "DROP TABLE t2;"}
	m3 := Migration{Version: "20261231081502", Name: "third_fwd", UpSQL: "ALTER TABLE t2 ADD COLUMN x INT;"}

	_ = runner.Register(m1)
	_ = runner.Register(m2)

	// DryRun executes zero mutating SQL.
	dryActions, err := runner.Up(context.Background(), UpOptions{DryRun: true})
	if err != nil || len(dryActions) != 2 || !dryActions[0].DryRun {
		t.Fatalf("unexpected dry-run result: %+v err=%v", dryActions, err)
	}
	if len(state.applied) != 0 {
		t.Fatal("DryRun must not record applied migrations")
	}

	// Batch 1.
	a1, err := runner.Up(context.Background(), UpOptions{})
	if err != nil || len(a1) != 2 || a1[0].Batch != 1 || a1[1].Batch != 1 {
		t.Fatalf("unexpected batch 1: %+v err=%v", a1, err)
	}

	// Batch 2 (forward-only).
	_ = runner.Register(m3)
	a2, err := runner.Up(context.Background(), UpOptions{})
	if err != nil || len(a2) != 1 || a2[0].Batch != 2 {
		t.Fatalf("unexpected batch 2: %+v err=%v", a2, err)
	}

	// Rollback latest batch (m3 has no Down) must fail loudly.
	if _, err := runner.Rollback(context.Background(), RollbackOptions{}); err == nil || !strings.Contains(err.Error(), "forward-only") {
		t.Fatalf("expected forward-only rollback error, got %v", err)
	}

	// Replace m3 with Down-capable copy for testing step rollback.
	runner.migrations[2].DownSQL = "ALTER TABLE t2 DROP COLUMN x;"
	runner.migrations[2].HasDown = true

	rb1, err := runner.Rollback(context.Background(), RollbackOptions{})
	if err != nil || len(rb1) != 1 || rb1[0].Version != m3.Version {
		t.Fatalf("expected batch 2 rollback of m3, got %+v err=%v", rb1, err)
	}

	// Rollback --step=1 reverts m2 only.
	rb2, err := runner.Rollback(context.Background(), RollbackOptions{Step: 1})
	if err != nil || len(rb2) != 1 || rb2[0].Version != m2.Version {
		t.Fatalf("expected step=1 rollback of m2, got %+v err=%v", rb2, err)
	}

	// Checksum drift detection.
	runner.migrations[0].Checksum = ChecksumString("MUTATED SQL")
	statuses, err := runner.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if statuses[0].State != StateModified || statuses[1].State != StatePending {
		t.Fatalf("unexpected statuses: %+v", statuses)
	}
	if _, err := runner.Up(context.Background(), UpOptions{}); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error on Up, got %v", err)
	}
}

func TestProductionFreshGuardAndTableNameSQLi(t *testing.T) {
	db, _ := openStubDB()
	defer db.Close()

	if _, err := New(db, PostgresDialect{}, WithTable("migrations; DROP TABLE users;--")); err == nil {
		t.Fatal("expected SQLi table name to be rejected")
	}

	runner, err := New(db, PostgresDialect{}, WithEnv("production"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := runner.Fresh(context.Background(), FreshOptions{Force: true}); err == nil {
		t.Fatal("expected Fresh in production without AllowDestructive to fail")
	}
	if _, err := runner.Fresh(context.Background(), FreshOptions{AllowDestructive: true}); err == nil {
		t.Fatal("expected Fresh in production without Force to fail")
	}
}
