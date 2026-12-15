package middleware

import (
	"bytes"
	"context"
	"net/http"
	"sync"
	"time"
)

type idempotencyCtxKey struct{}

var idempotencyAppliedKey = idempotencyCtxKey{}

type cachedResponse struct {
	statusCode int
	body       []byte
	headers    http.Header
	expiresAt  time.Time
}

var (
	idempotencyMu    sync.RWMutex
	idempotencyStore = make(map[string]cachedResponse)
	inFlightMu       sync.Mutex
	inFlightLocks    = make(map[string]*inFlightEntry)
)

type inFlightEntry struct {
	mu   sync.Mutex
	refs int
}

func acquireKeyLock(key string) func() {
	inFlightMu.Lock()
	entry, ok := inFlightLocks[key]
	if !ok {
		entry = &inFlightEntry{}
		inFlightLocks[key] = entry
	}
	entry.refs++
	inFlightMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		inFlightMu.Lock()
		entry.refs--
		if entry.refs <= 0 {
			delete(inFlightLocks, key)
		}
		inFlightMu.Unlock()
	}
}

func init() {
	// Background garbage collector for expired idempotency records
	go func() {
		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			idempotencyMu.Lock()
			now := time.Now()
			for k, v := range idempotencyStore {
				if now.After(v.expiresAt) {
					delete(idempotencyStore, k)
				}
			}
			idempotencyMu.Unlock()
		}
	}()
}

type responseRecorder struct {
	http.ResponseWriter
	statusCode int
	body       bytes.Buffer
}

func (r *responseRecorder) WriteHeader(code int) {
	r.statusCode = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

// Flush implements http.Flusher forwarding for SSE streaming and WebSockets.
func (r *responseRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// IdempotencyGuard catches X-Idempotency-Key headers on mutating requests and returns cached responses for network retries.
func IdempotencyGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent self-deadlock if IdempotencyGuard is mounted both globally and on a specific route
		if r.Context().Value(idempotencyAppliedKey) != nil {
			next.ServeHTTP(w, r)
			return
		}

		// Only inspect mutating HTTP methods (POST, PUT, PATCH, DELETE)
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}

		key := r.Header.Get("X-Idempotency-Key")
		if key == "" {
			key = r.Header.Get("Idempotency-Key")
		}

		if key == "" {
			next.ServeHTTP(w, r)
			return
		}

		// Composite key = IP + Method + Path + IdempotencyKey
		ip := ExtractIP(r)
		compositeKey := ip + ":" + r.Method + ":" + r.URL.Path + ":" + key

		// Serialize concurrent duplicate double-taps on the exact same idempotency key
		release := acquireKeyLock(compositeKey)
		defer release()

		// 1. Check if response is already cached for this idempotency key
		idempotencyMu.RLock()
		cached, exists := idempotencyStore[compositeKey]
		idempotencyMu.RUnlock()

		if exists && time.Now().Before(cached.expiresAt) {
			for k, values := range cached.headers {
				for _, val := range values {
					w.Header().Add(k, val)
				}
			}
			w.Header().Set("X-Cache", "IDEMPOTENCY-HIT")
			w.WriteHeader(cached.statusCode)
			_, _ = w.Write(cached.body)
			return
		}

		// 2. Intercept and record the response
		rec := &responseRecorder{
			ResponseWriter: w,
			statusCode:     http.StatusOK,
		}

		r = r.WithContext(context.WithValue(r.Context(), idempotencyAppliedKey, true))
		next.ServeHTTP(rec, r)

		// 3. Cache successful or client-error responses for 60 seconds (bounded to 5000 entries)
		if rec.statusCode < 500 {
			bodyCopy := append([]byte(nil), rec.body.Bytes()...)
			idempotencyMu.Lock()
			if len(idempotencyStore) >= 5000 {
				now := time.Now()
				for k, v := range idempotencyStore {
					if now.After(v.expiresAt) {
						delete(idempotencyStore, k)
					}
				}
			}
			if len(idempotencyStore) < 5000 {
				idempotencyStore[compositeKey] = cachedResponse{
					statusCode: rec.statusCode,
					body:       bodyCopy,
					headers:    rec.Header().Clone(),
					expiresAt:  time.Now().Add(60 * time.Second),
				}
			}
			idempotencyMu.Unlock()
		}
	})
}
