package middleware

import (
	"net/http"
	"strings"
	"time"

	"github.com/amarnathdbg101-coder/gox/envx"
	"github.com/amarnathdbg101-coder/gox/mwx"
)

// CORS handles Cross-Origin Resource Sharing and injects standard Security Headers using gox/mwx.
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

	corsMW := mwx.CORS(
		mwx.WithAllowOriginFunc(func(_ *http.Request, origin string) bool {
			if allowedOriginsEnv == "" || allowedOriginsEnv == "*" || origin == "" {
				return true
			}
			lowerOrigin := strings.ToLower(origin)
			isLocalhost := strings.HasPrefix(lowerOrigin, "http://localhost") ||
				strings.HasPrefix(lowerOrigin, "https://localhost") ||
				strings.HasPrefix(lowerOrigin, "http://127.0.0.1") ||
				strings.HasPrefix(lowerOrigin, "https://127.0.0.1") ||
				strings.HasPrefix(lowerOrigin, "http://10.0.2.2")
			isShopsiloDomain := strings.HasSuffix(lowerOrigin, ".shopsilo.in") ||
				lowerOrigin == "https://shopsilo.in" ||
				lowerOrigin == "http://shopsilo.in" ||
				lowerOrigin == "https://shop.shopsilo.in"
			return isLocalhost || isShopsiloDomain || allowedMap[lowerOrigin]
		}),
		mwx.WithAllowedMethods("GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"),
		mwx.WithAllowedHeaders(
			"Content-Type", "Authorization", "X-Requested-With", "Accept",
			"X-Device-Fingerprint", "X-Idempotency-Key", "Idempotency-Key",
			"X-Timezone", "X-Timezone-Offset", "Cache-Control", "Pragma",
		),
		mwx.WithExposedHeaders("ETag", "Content-Length", "Content-Disposition", "X-Idempotency-Key"),
		mwx.WithAllowCredentials(),
		mwx.WithCORSMaxAge(24*time.Hour),
	)

	secMW := mwx.SecurityHeaders(
		mwx.WithFrameOptions("DENY"),
		mwx.WithReferrerPolicy("strict-origin-when-cross-origin"),
		mwx.WithPermissionsPolicy("camera=(), microphone=(), payment=()"),
		mwx.WithCSP("default-src 'none'; frame-ancestors 'none'; sandbox;"),
		mwx.WithHSTS("max-age=31536000; includeSubDomains; preload"),
	)

	return secMW(corsMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-XSS-Protection", "1; mode=block")
		w.Header().Set("X-Permitted-Cross-Domain-Policies", "none")
		w.Header().Set("X-Download-Options", "noopen")
		next.ServeHTTP(w, r)
	})))
}
