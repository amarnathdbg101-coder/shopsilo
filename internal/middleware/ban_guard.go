// Package middleware provides HTTP interceptors.
package middleware

import (
	"context"
	"net/http"
	"shopMe/internal/handler/model"
	"shopMe/internal/handler/repository"
	"strings"
	"sync"
	"time"
)

type banCacheEntry struct {
	banned    bool
	expiresAt time.Time
}

var (
	banCacheMu sync.RWMutex
	banCache   = make(map[string]banCacheEntry)
)

func init() {
	// Background routine to prune expired cache records to prevent memory leak and CPU spikes
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		for range ticker.C {
			banCacheMu.Lock()
			now := time.Now()
			for k, v := range banCache {
				if now.After(v.expiresAt) {
					delete(banCache, k)
				}
			}
			banCacheMu.Unlock()
		}
	}()
}

// InvalidateBanCache clears cached blacklist lookups (called when admin updates blacklist)
func InvalidateBanCache() {
	banCacheMu.Lock()
	banCache = make(map[string]banCacheEntry)
	banCacheMu.Unlock()
}

func checkBannedCached(ctx context.Context, modRepo *repository.ModerationRepo, entityType, entityValue string) (bool, error) {
	if modRepo == nil {
		return false, nil
	}

	key := entityType + ":" + entityValue
	now := time.Now()

	banCacheMu.RLock()
	if entry, found := banCache[key]; found && now.Before(entry.expiresAt) {
		banCacheMu.RUnlock()
		return entry.banned, nil
	}
	banCacheMu.RUnlock()

	banned, err := modRepo.IsEntityBanned(ctx, entityType, entityValue)
	if err != nil {
		return false, err
	}

	banCacheMu.Lock()
	// Protect against unbounded memory growth under attack by pruning expired entries first
	if len(banCache) > 50000 {
		for k, v := range banCache {
			if now.After(v.expiresAt) {
				delete(banCache, k)
			}
		}
		if len(banCache) > 25000 {
			banCache = make(map[string]banCacheEntry) // Emergency reset
		}
	}
	banCache[key] = banCacheEntry{
		banned:    banned,
		expiresAt: now.Add(60 * time.Second),
	}
	banCacheMu.Unlock()

	return banned, nil
}

// ExtractClientIP obtains clean client IP address from proxy headers or remote address.
func ExtractClientIP(r *http.Request) string {
	return ExtractIP(r)
}

var (
	errNetworkBannedBody = []byte(`{"success":false,"error":"Access denied: This network has been suspended due to community safety violations."}`)
	errDeviceBannedBody  = []byte(`{"success":false,"error":"Access denied: This device has been suspended due to community safety violations."}`)
)

func writeForbidden(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write(body)
}

// BanGuard checks whether the connecting client IP or Device Fingerprint is in the banned_entities table.
func BanGuard(modRepo *repository.ModerationRepo) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if modRepo == nil {
				next.ServeHTTP(w, r)
				return
			}

			clientIP := ExtractClientIP(r)
			deviceFP := strings.TrimSpace(r.Header.Get("X-Device-Fingerprint"))

			// Fast cached check IP
			if clientIP != "" && clientIP != "127.0.0.1" && clientIP != "::1" {
				banned, err := checkBannedCached(r.Context(), modRepo, model.EntityTypeIP, clientIP)
				if err == nil && banned {
					writeForbidden(w, errNetworkBannedBody)
					return
				}
			}

			// Fast cached check Device Fingerprint
			if deviceFP != "" {
				banned, err := checkBannedCached(r.Context(), modRepo, model.EntityTypeDeviceID, deviceFP)
				if err == nil && banned {
					writeForbidden(w, errDeviceBannedBody)
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}
