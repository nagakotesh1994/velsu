// Command velsu is the standalone, zero-dependency CLI for Velsu framework tasks.
//
// `velsu make:migration` works completely standalone without any database driver.
// Because Go compiles database drivers statically into binaries, DB-executing
// commands (migrate, migrate:status, migrate:rollback, migrate:fresh) should be
// run via your application binary wired with migrate.RunCLI(...).
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/nagakotesh1994/velsu/pkg/migrate"
)

const version = "0.2.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(run(ctx, os.Args[1:]))
}

func run(ctx context.Context, args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printUsage()
		return 0
	}

	if args[0] == "version" || args[0] == "--version" {
		fmt.Printf("velsu %s\n", version)
		return 0
	}

	if migrate.IsCLICommand(args) {
		return migrate.RunCLI(ctx, args, migrate.CLIConfig{
			Env:    os.Getenv("APP_ENV"),
			Stdout: os.Stdout,
			Stderr: os.Stderr,
		})
	}

	fmt.Fprintf(os.Stderr, "error: unknown command %q\n\n", args[0])
	printUsage()
	return 2
}

func printUsage() {
	fmt.Print(`Velsu CLI (zero-dependency core)

Usage:
  velsu <command> [flags]

Standalone commands:
  make:migration [--dir=database/migrations] [--format=sql|go] <name>
      Create a UTC-timestamped SQL or Go migration file.
  version
      Print the Velsu CLI version.
  help
      Show this help message.

Database migration commands (run via your compiled app binary using migrate.RunCLI):
  migrate          [--force] [--dry-run] [--dir=...] [--table=...] [--seed]
  migrate:status   [--dir=...] [--table=...]
  migrate:rollback [--step=N] [--force] [--dry-run] [--dir=...] [--table=...]
  migrate:fresh    [--force] [--allow-destructive] [--dir=...] [--table=...] [--seed]

Note:
  Core Velsu ships with zero external dependencies and does not bundle database
  drivers in the standalone CLI. Wire migrate.RunCLI(...) into your app's main.go
  with your compiled driver (e.g. github.com/jackc/pgx/v5/stdlib for PostgreSQL
  or modernc.org/sqlite for pure-Go SQLite) so production servers run:
    ./your-app migrate --force
`)
}
