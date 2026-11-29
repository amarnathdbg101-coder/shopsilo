// Package servers provides HTTP server creation, lifecycle management, and graceful shutdown.
package servers

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.uber.org/zap"
)

const (
	defaultPort               = "8080"
	defaultReadHeaderTimeout  = 10 * time.Second
	defaultReadTimeout        = 120 * time.Second // Allows bulk product CSV/Excel uploads
	defaultWriteTimeout       = 120 * time.Second // Allows long streaming report generation & bulk imports
	defaultIdleTimeout        = 120 * time.Second
	defaultMaxHeaderBytes     = 1 << 20          // 1 MiB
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

	return &http.Server{
		Addr:              net.JoinHostPort("0.0.0.0", cleanPort),
		Handler:           handler,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       defaultReadTimeout,
		WriteTimeout:      defaultWriteTimeout,
		IdleTimeout:       defaultIdleTimeout,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
	}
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
	// 1. Listen for OS termination signals (SIGINT, SIGTERM)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	sig := <-stop
	signal.Stop(stop) // Deregister signal notifier to prevent leaks

	if logger != nil {
		logger.Info("shutdown signal received, stopping services gracefully...", zap.String("signal", sig.String()))
	}

	// 2. Stop application background workers context
	if stopApp != nil {
		stopApp()
	}

	// 3. Gracefully shutdown HTTP server with a timeout deadline
	ctx, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
	defer cancel()

	if server != nil {
		if err := server.Shutdown(ctx); err != nil {
			if logger != nil {
				logger.Error("server forced to shutdown due to timeout or error", zap.Error(err))
			}
		} else if logger != nil {
			logger.Info("http listener closed, active connections finished")
		}
	}

	// 4. Drain background worker goroutines (if WaitGroup provided)
	if len(wg) > 0 && wg[0] != nil {
		if logger != nil {
			logger.Info("waiting for background workers to complete cleanly...")
		}
		done := make(chan struct{})
		go func() {
			wg[0].Wait()
			close(done)
		}()

		select {
		case <-done:
			if logger != nil {
				logger.Info("all background workers terminated gracefully")
			}
		case <-time.After(defaultWorkerDrainTimeout):
			if logger != nil {
				logger.Warn("background workers drain timed out, proceeding with exit")
			}
		}
	}

	if logger != nil {
		logger.Info("server exited cleanly")
		_ = logger.Sync() // Flush buffered logs before termination
	}
}
