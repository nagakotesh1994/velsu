// Command migrations demonstrates wiring embed.FS and migrate.RunCLI into a
// compiled Velsu application binary without adding drivers to core Velsu.
//
// In your own application repository, import your chosen database/sql driver:
//
//	import _ "github.com/jackc/pgx/v5/stdlib" // PostgreSQL ("pgx")
//	// or
//	import _ "modernc.org/sqlite"             // Pure-Go SQLite ("sqlite")
package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/migrate"
	"github.com/nagakotesh1994/velsu/pkg/response"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	args := os.Args[1:]
	if migrate.IsCLICommand(args) {
		code := migrate.RunCLI(ctx, args, migrate.CLIConfig{
			FS:  embeddedMigrations,
			Dir: "migrations",
			Env: os.Getenv("APP_ENV"),
			OpenDB: func(ctx context.Context) (*sql.DB, migrate.Dialect, error) {
				dsn := os.Getenv("DATABASE_URL")
				driver := os.Getenv("DB_DRIVER")
				if driver == "" {
					driver = "pgx"
				}
				if dsn == "" {
					return nil, nil, errors.New("DATABASE_URL is required (see docs/MIGRATIONS.md for Postgres/SQLite driver setup)")
				}
				dialect, err := migrate.ParseDialect(driver)
				if err != nil {
					return nil, nil, err
				}
				db, err := sql.Open(driver, dsn)
				if err != nil {
					return nil, nil, fmt.Errorf("open %s (%s): %w", driver, migrate.RedactDSN(dsn), err)
				}
				return db, dialect, nil
			},
		})
		os.Exit(code)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	app := velsu.New(velsu.WithLogger(logger))
	app.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := response.JSON(w, http.StatusOK, map[string]string{"status": "ok", "framework": "velsu"}); err != nil {
			logger.ErrorContext(r.Context(), "failed to write healthz", slog.Any("error", err))
		}
	})

	addr := ":8080"
	logger.Info("starting server", slog.String("addr", addr))
	if err := app.Run(ctx, addr); err != nil {
		logger.Error("server exited with error", slog.Any("error", err))
		os.Exit(1)
	}
}
