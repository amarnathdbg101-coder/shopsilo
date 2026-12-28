package middleware

import (
	"net/http"

	"github.com/amarnathdbg101-coder/gox/mwx"
)

// SecurityHeaders injects OWASP production-grade HTTP security headers via gox/mwx
// to protect against clickjacking, MIME-sniffing, XSS, and downgrade attacks.
func SecurityHeaders(next http.Handler) http.Handler {
	secMW := mwx.SecurityHeaders(
		mwx.WithFrameOptions("SAMEORIGIN"),
		mwx.WithReferrerPolicy("strict-origin-when-cross-origin"),
		mwx.WithPermissionsPolicy("camera=(), microphone=(), payment=()"),
		mwx.WithHSTS("max-age=31536000; includeSubDomains; preload"),
	)

	return secMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-XSS-Protection", "1; mode=block")
		w.Header().Set("X-Permitted-Cross-Domain-Policies", "none")
		next.ServeHTTP(w, r)
	}))
}
