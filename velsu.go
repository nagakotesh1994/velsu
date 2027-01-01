// Package velsu provides a lightweight, idiomatic Go web framework built
// directly on the standard net/http library.
package velsu

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/router"
)

const (
	defaultReadHeaderTimeout = 5 * time.Second
	defaultReadTimeout       = 15 * time.Second
	defaultWriteTimeout      = 30 * time.Second
	defaultIdleTimeout       = 60 * time.Second
	defaultShutdownTimeout   = 10 * time.Second
)

// Type aliases exposing core framework primitives at the root package.
type (
	// Router wraps net/http.ServeMux with grouping and middleware chaining.
	Router = router.Router
	// Registrar is satisfied by *App and *Router for generic handler registration.
	Registrar = router.Registrar
	// RouteInfo describes a registered route.
	RouteInfo = router.RouteInfo
	// Authorizer enforces transport-independent access policy for both REST and MCP.
	Authorizer = router.Authorizer
	// Middleware wraps an http.Handler with cross-cutting behavior.
	Middleware = middleware.Middleware
	// Empty marks a typed handler request or response with no JSON body.
	Empty = router.Empty
	// HandlerFunc is a generic typed request handler.
	HandlerFunc[Req, Res any] = router.HandlerFunc[Req, Res]
	// HandlerOption customizes a typed handler registered with Handle.
	HandlerOption = router.HandlerOption
)

// Re-exported handler option helpers.
var (
	WithParams                = router.WithParams
	WithStatus                = router.WithStatus
	WithDisallowUnknownFields = router.WithDisallowUnknownFields
	WithSkipValidation        = router.WithSkipValidation
	WithSummary               = router.WithSummary
	WithDescription           = router.WithDescription
	WithTags                  = router.WithTags
	WithOperationID           = router.WithOperationID
	WithAuthorizer            = router.WithAuthorizer
	WithMCPTool               = router.WithMCPTool
	WithAllowPublicMCP        = router.WithAllowPublicMCP
)

// ServerConfig controls HTTP server timeouts and graceful shutdown behavior.
type ServerConfig struct {
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
}

func defaultServerConfig() ServerConfig {
	return ServerConfig{
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       defaultReadTimeout,
		WriteTimeout:      defaultWriteTimeout,
		IdleTimeout:       defaultIdleTimeout,
		ShutdownTimeout:   defaultShutdownTimeout,
	}
}

type config struct {
	logger       *slog.Logger
	maxBodyBytes int64
	server       ServerConfig
}

// Option configures an App created by New.
type Option func(*config)

// WithLogger sets the structured slog.Logger used by the framework.
func WithLogger(logger *slog.Logger) Option {
	return func(c *config) {
		if logger != nil {
			c.logger = logger
		}
	}
}

// WithMaxBodyBytes sets the maximum JSON request body size accepted by typed handlers.
func WithMaxBodyBytes(n int64) Option {
	return func(c *config) {
		if n > 0 {
			c.maxBodyBytes = n
		}
	}
}

// WithServerConfig overrides the HTTP server timeouts and graceful shutdown timeout.
// Zero-valued fields retain their framework defaults.
func WithServerConfig(sc ServerConfig) Option {
	return func(c *config) {
		if sc.ReadHeaderTimeout > 0 {
			c.server.ReadHeaderTimeout = sc.ReadHeaderTimeout
		}
		if sc.ReadTimeout > 0 {
			c.server.ReadTimeout = sc.ReadTimeout
		}
		if sc.WriteTimeout > 0 {
			c.server.WriteTimeout = sc.WriteTimeout
		}
		if sc.IdleTimeout > 0 {
			c.server.IdleTimeout = sc.IdleTimeout
		}
		if sc.ShutdownTimeout > 0 {
			c.server.ShutdownTimeout = sc.ShutdownTimeout
		}
	}
}

// WithWriteTimeout sets the HTTP server WriteTimeout explicitly.
// Passing 0 disables the server-wide write timeout (useful for long-lived SSE
// or streaming servers). Negative values are ignored.
func WithWriteTimeout(d time.Duration) Option {
	return func(c *config) {
		if d >= 0 {
			c.server.WriteTimeout = d
		}
	}
}

// App is the top-level Velsu application container combining a root Router with
// net/http server lifecycle and graceful shutdown management.
type App struct {
	*router.Router
	logger *slog.Logger
	server ServerConfig
}

// New creates a new Velsu App with sensible production defaults.
func New(opts ...Option) *App {
	cfg := config{
		logger: slog.Default(),
		server: defaultServerConfig(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	routerOpts := []router.Option{router.WithLogger(cfg.logger)}
	if cfg.maxBodyBytes > 0 {
		routerOpts = append(routerOpts, router.WithMaxBodyBytes(cfg.maxBodyBytes))
	}

	return &App{
		Router: router.New(routerOpts...),
		logger: cfg.logger,
		server: cfg.server,
	}
}

// Handle registers a generic typed JSON handler on an *App or route group (*Router).
func Handle[Req, Res any](r Registrar, pattern string, fn HandlerFunc[Req, Res], opts ...HandlerOption) {
	router.HandleTyped(r, pattern, fn, opts...)
}

// Run listens on addr and serves HTTP requests until ctx is canceled or an error occurs.
// When ctx is canceled, Run gracefully shuts down the server using the configured ShutdownTimeout.
func (a *App) Run(ctx context.Context, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return a.Serve(ctx, ln)
}

// Serve serves HTTP requests on ln until ctx is canceled or the server encounters an error.
// It freezes route registration before accepting connections and gracefully drains
// in-flight requests within ShutdownTimeout when ctx is canceled.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	a.Freeze()
	srv := &http.Server{
		Handler:           a,
		ReadHeaderTimeout: a.server.ReadHeaderTimeout,
		ReadTimeout:       a.server.ReadTimeout,
		WriteTimeout:      a.server.WriteTimeout,
		IdleTimeout:       a.server.IdleTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.server.ShutdownTimeout)
		defer cancel()

		shutdownErr := srv.Shutdown(shutdownCtx)
		serveErr := <-errCh
		if shutdownErr != nil {
			return shutdownErr
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
		return nil
	}
}
