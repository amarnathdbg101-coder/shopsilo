package middleware

import (
	"net/http"
	"strings"

	"github.com/amarnathdbg101-coder/gox/envx"
)

// CORS handles Cross-Origin Resource Sharing and injects standard Security Headers
func CORS(next http.Handler) http.Handler {
	allowedOriginsEnv := envx.Get("ALLOWED_ORIGINS", "")
	allowedMap := make(map[string]bool)

	if allowedOriginsEnv != "" && allowedOriginsEnv != "*" {
		for _, o := range strings.Split(allowedOriginsEnv, ",") {
			trimmed := strings.ToLower(strings.TrimSpace(o))
			if trimmed != "" {
				allowedMap[trimmed] = true
			}
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")

		// 1. CORS Configuration
		isLocalhost := origin == "" ||
			strings.HasPrefix(origin, "http://localhost") ||
			strings.HasPrefix(origin, "https://localhost") ||
			strings.HasPrefix(origin, "http://127.0.0.1") ||
			strings.HasPrefix(origin, "https://127.0.0.1") ||
			strings.HasPrefix(origin, "http://10.0.2.2")

		lowerOrigin := strings.ToLower(origin)
		isShopsiloDomain := strings.HasSuffix(lowerOrigin, ".shopsilo.in") ||
			lowerOrigin == "https://shopsilo.in" ||
			lowerOrigin == "http://shopsilo.in" ||
			lowerOrigin == "https://shop.shopsilo.in"

		if allowedOriginsEnv == "" || allowedOriginsEnv == "*" || isLocalhost || isShopsiloDomain || allowedMap[lowerOrigin] {
			if origin != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Vary", "Origin")
			} else {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			}
		}

		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With, Accept, X-Device-Fingerprint, X-Idempotency-Key, Idempotency-Key, X-Timezone, X-Timezone-Offset, Cache-Control, Pragma")
		w.Header().Set("Access-Control-Expose-Headers", "ETag, Content-Length, Content-Disposition, X-Idempotency-Key")
		w.Header().Set("Access-Control-Max-Age", "86400")

		// 2. Production Security Headers
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-XSS-Protection", "1; mode=block")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox;")
		w.Header().Set("X-Permitted-Cross-Domain-Policies", "none")
		w.Header().Set("X-Download-Options", "noopen")
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}
