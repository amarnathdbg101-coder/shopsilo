// Package middleware provides HTTP interceptors.
package middleware

import (
	"context"
	"net/http"
	"shopMe/internal/handler/model"
	"shopMe/internal/handler/repository"
	"strings"
	"time"

	"github.com/amarnathdbg101-coder/gox/cachex"
)

var banCache = cachex.New[string, bool](
	cachex.WithMaxEntries[string, bool](50000),
	cachex.WithDefaultTTL[string, bool](60*time.Second),
)

// InvalidateBanCache clears cached blacklist lookups (called when admin updates blacklist).
func InvalidateBanCache() {
	banCache.Clear()
}

func checkBannedCached(ctx context.Context, modRepo *repository.ModerationRepo, entityType, entityValue string) (bool, error) {
	if modRepo == nil {
		return false, nil
	}

	key := entityType + ":" + entityValue
	return banCache.GetOrLoad(ctx, key, 60*time.Second, func(loadCtx context.Context) (bool, error) {
		return modRepo.IsEntityBanned(loadCtx, entityType, entityValue)
	})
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
