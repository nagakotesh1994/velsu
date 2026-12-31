package migrate

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"
)

// CLIConfig configures the reusable migration subcommand runner used inside
// compiled Go application binaries (e.g. `./app migrate --force`).
type CLIConfig struct {
	// OpenDB opens a *sql.DB connection and returns its matching Dialect.
	// Not required for `make:migration`.
	OpenDB func(ctx context.Context) (*sql.DB, Dialect, error)
	// FS provides embedded *.sql migrations (e.g. embed.FS). When nil or when
	// --dir is explicitly passed, os.DirFS(dir) is used.
	FS fs.FS
	// Dir is the directory inside FS (or on disk) containing *.sql files.
	// Defaults to "database/migrations".
	Dir string
	// Table overrides the default tracking table name (velsu_migrations).
	Table string
	// Env specifies APP_ENV (defaults to os.Getenv("APP_ENV")).
	Env string
	// GoMigrations lists code-defined migrations registered alongside SQL files.
	GoMigrations []Migration
	// Seed is invoked when --seed is passed to migrate or migrate:fresh.
	Seed SeedFunc
	// Stdout / Stderr default to os.Stdout / os.Stderr.
	Stdout io.Writer
	Stderr io.Writer
	// Now overrides the timestamp generator (defaults to time.Now().UTC).
	Now func() time.Time
}

// IsCLICommand reports whether args[0] is a Velsu migration CLI command.
func IsCLICommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "make:migration", "migrate", "migrate:status", "migrate:rollback", "migrate:fresh":
		return true
	default:
		return false
	}
}

// RunCLI executes a migration subcommand and returns a process exit code (0 on success).
func RunCLI(ctx context.Context, args []string, cfg CLIConfig) int {
	stdout := cfg.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := cfg.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	dir := cfg.Dir
	if dir == "" {
		dir = "database/migrations"
	}
	table := cfg.Table
	if table == "" {
		table = DefaultTable
	}
	env := cfg.Env
	if env == "" {
		env = os.Getenv("APP_ENV")
	}
	env = strings.ToLower(strings.TrimSpace(env))
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	if len(args) == 0 {
		writeLine(stderr, "error: missing migration command")
		return 2
	}

	cmd := args[0]
	cmdArgs := args[1:]

	switch cmd {
	case "make:migration":
		fsFlags := flag.NewFlagSet("make:migration", flag.ContinueOnError)
		fsFlags.SetOutput(stderr)
		targetDir := fsFlags.String("dir", dir, "directory to create migration file in")
		format := fsFlags.String("format", "sql", "migration format (sql or go)")
		if err := fsFlags.Parse(cmdArgs); err != nil {
			return 2
		}
		if fsFlags.NArg() != 1 {
			writeLine(stderr, "usage: make:migration [--dir=database/migrations] [--format=sql|go] <name>")
			return 2
		}
		path, err := GenerateMigrationFile(*targetDir, fsFlags.Arg(0), *format, nowFn())
		if err != nil {
			writeLine(stderr, "error: "+err.Error())
			return 1
		}
		writeLine(stdout, "Created migration: "+path)
		return 0

	case "migrate":
		fsFlags := flag.NewFlagSet("migrate", flag.ContinueOnError)
		fsFlags.SetOutput(stderr)
		force := fsFlags.Bool("force", false, "allow running migrations in production")
		dryRun := fsFlags.Bool("dry-run", false, "show planned migrations without executing")
		targetDir := fsFlags.String("dir", dir, "migrations directory")
		tableName := fsFlags.String("table", table, "tracking table name")
		seed := fsFlags.Bool("seed", false, "run seed callback after migrating")
		if err := fsFlags.Parse(cmdArgs); err != nil {
			return 2
		}
		if env == "production" && !*force && !*dryRun {
			writeLine(stderr, "error: refusing to run migrate in production without --force")
			return 1
		}
		runner, closeDB, err := buildCLIRunner(ctx, cfg, *targetDir, *tableName, env, nowFn, hasExplicitFlag(cmdArgs, "dir"))
		if err != nil {
			writeLine(stderr, "error: "+err.Error())
			return 1
		}
		defer closeDB(stderr)

		actions, err := runner.Up(ctx, UpOptions{DryRun: *dryRun, Seed: *seed})
		if err != nil {
			writeLine(stderr, "error: "+err.Error())
			return 1
		}
		if len(actions) == 0 {
			writeLine(stdout, "Nothing to migrate.")
			return 0
		}
		for _, a := range actions {
			prefix := "Migrated"
			if a.DryRun {
				prefix = "[dry-run] Would migrate"
			}
			writeLine(stdout, fmt.Sprintf("%s: %s_%s (batch %d)", prefix, a.Version, a.Name, a.Batch))
		}
		return 0

	case "migrate:status":
		fsFlags := flag.NewFlagSet("migrate:status", flag.ContinueOnError)
		fsFlags.SetOutput(stderr)
		targetDir := fsFlags.String("dir", dir, "migrations directory")
		tableName := fsFlags.String("table", table, "tracking table name")
		if err := fsFlags.Parse(cmdArgs); err != nil {
			return 2
		}
		runner, closeDB, err := buildCLIRunner(ctx, cfg, *targetDir, *tableName, env, nowFn, hasExplicitFlag(cmdArgs, "dir"))
		if err != nil {
			writeLine(stderr, "error: "+err.Error())
			return 1
		}
		defer closeDB(stderr)

		entries, err := runner.Status(ctx)
		if err != nil {
			writeLine(stderr, "error: "+err.Error())
			return 1
		}
		if len(entries) == 0 {
			writeLine(stdout, "No migrations found.")
			return 0
		}
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "VERSION\tNAME\tBATCH\tSTATUS\tAPPLIED AT")
		for _, e := range entries {
			batchStr := "-"
			if e.Batch > 0 {
				batchStr = fmt.Sprintf("%d", e.Batch)
			}
			appliedStr := "-"
			if !e.AppliedAt.IsZero() {
				appliedStr = e.AppliedAt.UTC().Format(time.RFC3339)
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.Version, e.Name, batchStr, e.State, appliedStr)
		}
		if err := tw.Flush(); err != nil {
			writeLine(stderr, "error: flush status output: "+err.Error())
			return 1
		}
		return 0

	case "migrate:rollback":
		fsFlags := flag.NewFlagSet("migrate:rollback", flag.ContinueOnError)
		fsFlags.SetOutput(stderr)
		step := fsFlags.Int("step", 0, "number of migrations to rollback (default: latest batch)")
		force := fsFlags.Bool("force", false, "allow rolling back migrations in production")
		dryRun := fsFlags.Bool("dry-run", false, "show planned rollbacks without executing")
		targetDir := fsFlags.String("dir", dir, "migrations directory")
		tableName := fsFlags.String("table", table, "tracking table name")
		if err := fsFlags.Parse(cmdArgs); err != nil {
			return 2
		}
		if env == "production" && !*force && !*dryRun {
			writeLine(stderr, "error: refusing to run migrate:rollback in production without --force")
			return 1
		}
		runner, closeDB, err := buildCLIRunner(ctx, cfg, *targetDir, *tableName, env, nowFn, hasExplicitFlag(cmdArgs, "dir"))
		if err != nil {
			writeLine(stderr, "error: "+err.Error())
			return 1
		}
		defer closeDB(stderr)

		actions, err := runner.Rollback(ctx, RollbackOptions{Step: *step, DryRun: *dryRun})
		if err != nil {
			writeLine(stderr, "error: "+err.Error())
			return 1
		}
		if len(actions) == 0 {
			writeLine(stdout, "Nothing to rollback.")
			return 0
		}
		for _, a := range actions {
			prefix := "Rolled back"
			if a.DryRun {
				prefix = "[dry-run] Would rollback"
			}
			writeLine(stdout, fmt.Sprintf("%s: %s_%s (batch %d)", prefix, a.Version, a.Name, a.Batch))
		}
		return 0

	case "migrate:fresh":
		fsFlags := flag.NewFlagSet("migrate:fresh", flag.ContinueOnError)
		fsFlags.SetOutput(stderr)
		force := fsFlags.Bool("force", false, "confirm destructive operation")
		allowDestructive := fsFlags.Bool("allow-destructive", false, "explicitly allow dropping all tables in production")
		targetDir := fsFlags.String("dir", dir, "migrations directory")
		tableName := fsFlags.String("table", table, "tracking table name")
		seed := fsFlags.Bool("seed", false, "run seed callback after recreating schema")
		if err := fsFlags.Parse(cmdArgs); err != nil {
			return 2
		}
		if env == "production" && (!*force || !*allowDestructive) {
			writeLine(stderr, "error: refusing to run migrate:fresh in production without both --force and --allow-destructive")
			return 1
		}
		runner, closeDB, err := buildCLIRunner(ctx, cfg, *targetDir, *tableName, env, nowFn, hasExplicitFlag(cmdArgs, "dir"))
		if err != nil {
			writeLine(stderr, "error: "+err.Error())
			return 1
		}
		defer closeDB(stderr)

		actions, err := runner.Fresh(ctx, FreshOptions{
			Force:            *force,
			AllowDestructive: *allowDestructive,
			Seed:             *seed,
		})
		if err != nil {
			writeLine(stderr, "error: "+err.Error())
			return 1
		}
		writeLine(stdout, fmt.Sprintf("Fresh complete: applied %d migration(s).", len(actions)))
		return 0

	default:
		writeLine(stderr, fmt.Sprintf("error: unknown command %q", cmd))
		return 2
	}
}

func buildCLIRunner(ctx context.Context, cfg CLIConfig, dir, table, env string, nowFn func() time.Time, dirExplicit bool) (*Runner, func(io.Writer), error) {
	if cfg.OpenDB == nil {
		return nil, nil, fmt.Errorf("no database driver configured in this binary; wire migrate.RunCLI inside your application binary with your compiled driver (e.g. pgx/v5/stdlib or modernc.org/sqlite)")
	}
	db, dialect, err := cfg.OpenDB(ctx)
	if err != nil {
		return nil, nil, err
	}
	closeDB := func(stderr io.Writer) {
		if err := db.Close(); err != nil {
			writeLine(stderr, "error: close database: "+err.Error())
		}
	}

	opts := []Option{
		WithTable(table),
		WithEnv(env),
		WithClock(nowFn),
	}
	if cfg.Seed != nil {
		opts = append(opts, WithSeed(cfg.Seed))
	}
	runner, err := New(db, dialect, opts...)
	if err != nil {
		closeDB(io.Discard)
		return nil, nil, err
	}

	var fsys fs.FS
	loadDir := dir
	if cfg.FS != nil && !dirExplicit {
		fsys = cfg.FS
	} else {
		fsys = os.DirFS(dir)
		loadDir = "."
	}
	if err := runner.LoadFromFS(fsys, loadDir); err != nil {
		closeDB(io.Discard)
		return nil, nil, err
	}
	for _, m := range cfg.GoMigrations {
		if err := runner.Register(m); err != nil {
			closeDB(io.Discard)
			return nil, nil, err
		}
	}
	return runner, closeDB, nil
}

func hasExplicitFlag(args []string, name string) bool {
	prefix := "--" + name
	shortPrefix := "-" + name
	for _, a := range args {
		if a == prefix || strings.HasPrefix(a, prefix+"=") || a == shortPrefix || strings.HasPrefix(a, shortPrefix+"=") {
			return true
		}
	}
	return false
}

var (
	mysqlDSNPasswordRegex = regexp.MustCompile(`^([^:@/]+):([^@]*)@((?:tcp|unix|udp|cloudsql)\([^)]*\)|[^/\s]*)(/.*)?$`)
	kvPasswordRegex       = regexp.MustCompile(`(?i)\b(password|passwd|pwd)=('[^']*'|"[^"]*"|\S+)`)
)

// RedactDSN masks passwords in URL-style DSNs (including sensitive query params),
// MySQL driver DSNs (user:pass@tcp(host)/db), and libpq keyword/value DSNs
// (password=...) before logging or displaying (MIG-05.07).
func RedactDSN(dsn string) string {
	if strings.Contains(dsn, "://") {
		if u, err := url.Parse(dsn); err == nil {
			changed := false
			if u.User != nil {
				if _, hasPwd := u.User.Password(); hasPwd {
					u.User = url.UserPassword(u.User.Username(), "REDACTED")
					changed = true
				}
			}
			if q := u.Query(); len(q) > 0 {
				for k := range q {
					switch strings.ToLower(k) {
					case "password", "passwd", "pwd", "pass", "secret", "token":
						q.Set(k, "REDACTED")
						changed = true
					}
				}
				if changed {
					u.RawQuery = q.Encode()
				}
			}
			if changed {
				return u.String()
			}
			return dsn
		}
	}

	if m := mysqlDSNPasswordRegex.FindStringSubmatch(dsn); m != nil {
		return m[1] + ":REDACTED@" + m[3] + m[4]
	}

	return kvPasswordRegex.ReplaceAllString(dsn, "${1}=REDACTED")
}

func writeLine(w io.Writer, msg string) {
	if _, err := fmt.Fprintln(w, msg); err != nil {
		// Best-effort CLI stream write; stderr/stdout is closed or broken.
		return
	}
}
