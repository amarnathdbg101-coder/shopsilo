package middleware

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/amarnathdbg101-coder/gox/envx"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

var (
	globalLogger     *zap.Logger
	globalLoggerOnce sync.Once
)

// New initializes and returns a configured singleton *zap.Logger
func New() *zap.Logger {
	globalLoggerOnce.Do(func() {
		var config zap.Config
		if strings.ToLower(envx.Get("ENV", "")) == "production" {
			config = zap.NewProductionConfig()
			config.EncoderConfig.TimeKey = "ts"
			config.EncoderConfig.EncodeTime = zapcore.EpochMillisTimeEncoder
		} else {
			config = zap.NewDevelopmentConfig()
			config.EncoderConfig.EncodeLevel = zapcore.CapitalColorLevelEncoder
		}

		logger, err := config.Build()
		if err != nil {
			globalLogger = zap.NewExample()
			return
		}
		globalLogger = logger
	})

	return globalLogger
}

// Logger intercepts HTTP requests and emits high-performance structured Zap logs.
func Logger(next http.Handler) http.Handler {
	logger := New()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Noise Filter: Skip logging for automated health check probes
		if r.URL.Path == "/health" || r.URL.Path == "/ping" {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()
		wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}

		next.ServeHTTP(wrapped, r)

		duration := time.Since(start)

		logger.Info("http_request",
			zap.String("method", r.Method),
			zap.String("path", r.URL.Path),
			zap.Int("status", wrapped.statusCode),
			zap.Int64("duration_ms", duration.Milliseconds()),
			zap.String("ip", ExtractIP(r)),
			zap.String("user_agent", r.UserAgent()),
		)
	})
}

type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// Flush implements http.Flusher forwarding for SSE streaming and WebSockets.
func (rw *responseWriter) Flush() {
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}
