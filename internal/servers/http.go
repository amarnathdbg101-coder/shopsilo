// Package servers provides HTTP server creation, lifecycle management, and graceful shutdown.
package servers

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/amarnathdbg101-coder/gox/concx"
	"github.com/amarnathdbg101-coder/gox/httpx"
	"go.uber.org/zap"
)

const (
	defaultPort               = "8080"
	defaultReadHeaderTimeout  = 10 * time.Second
	defaultReadTimeout        = 120 * time.Second // Allows bulk product CSV/Excel uploads
	defaultWriteTimeout       = 120 * time.Second // Allows long streaming report generation & bulk imports
	defaultIdleTimeout        = 120 * time.Second
	defaultMaxHeaderBytes     = 1 << 20 // 1 MiB
	defaultShutdownTimeout    = 15 * time.Second
	defaultWorkerDrainTimeout = 10 * time.Second
)

// NewServer configures a hardened, production-ready *http.Server instance.
// Handles port formatting (with or without colon, e.g. ":8080" or "8080").
func NewServer(port string, handler http.Handler) *http.Server {
	cleanPort := strings.TrimSpace(port)
	if cleanPort == "" {
		cleanPort = defaultPort
	}
	// Support both ":8080" and "8080" formats
	cleanPort = strings.TrimPrefix(cleanPort, ":")

	srv := httpx.NewServer(
		net.JoinHostPort("0.0.0.0", cleanPort),
		handler,
		httpx.WithReadTimeout(defaultReadTimeout),
		httpx.WithWriteTimeout(defaultWriteTimeout),
		httpx.WithIdleTimeout(defaultIdleTimeout),
	)
	srv.ReadHeaderTimeout = defaultReadHeaderTimeout
	return srv
}

// StartServer starts the HTTP server in a separate background goroutine.
// Logs fatal error only if listener fails (ignoring expected http.ErrServerClosed on shutdown).
func StartServer(server *http.Server, logger *zap.Logger) {
	if server == nil {
		if logger != nil {
			logger.Fatal("cannot start nil server")
		}
		return
	}

	go func() {
		if logger != nil {
			logger.Info("server starting", zap.String("addr", server.Addr))
		}
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			if logger != nil {
				logger.Fatal("server failed to start or listen", zap.Error(err))
			}
		}
	}()
}

// GracefulShutdown coordinates a clean, non-disruptive teardown of the HTTP server
// and all dependent background workers upon receiving SIGINT or SIGTERM signals.
func GracefulShutdown(server *http.Server, stopApp context.CancelFunc, logger *zap.Logger, wg ...*sync.WaitGroup) {
	sd := concx.NewShutdown()

	// Registered in reverse of execution order (concx.Shutdown runs hooks in LIFO order):
	// 1. stopApp -> 2. server.Shutdown -> 3. wg.Wait
	if len(wg) > 0 && wg[0] != nil {
		waitGroup := wg[0]
		sd.Register("background-workers", func(ctx context.Context) error {
			done := make(chan struct{})
			go func() {
				waitGroup.Wait()
				close(done)
			}()
			select {
			case <-done:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}
	if server != nil {
		sd.Register("http-server", func(ctx context.Context) error {
			return server.Shutdown(ctx)
		})
	}
	if stopApp != nil {
		sd.Register("app-context", func(_ context.Context) error {
			stopApp()
			return nil
		})
	}

	if err := sd.WaitForSignal(context.Background(), defaultShutdownTimeout); err != nil {
		if logger != nil {
			logger.Warn("graceful shutdown completed with warning", zap.Error(err))
		}
	} else if logger != nil {
		logger.Info("server exited cleanly")
	}
	if logger != nil {
		_ = logger.Sync()
	}
}
