package middleware

import (
	"net/http"
	"strings"
)

// RequireRole enforces role-based access control (RBAC) with case-insensitive role matching.
func RequireRole(roles ...string) func(http.Handler) http.Handler {
	roleMap := make(map[string]bool, len(roles))
	for _, r := range roles {
		clean := strings.ToLower(strings.TrimSpace(r))
		if clean != "" {
			roleMap[clean] = true
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := GetUserFromContext(r.Context())
			if claims == nil {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"success":false,"error":"unauthorized"}`))
				return
			}

			userRole := strings.ToLower(strings.TrimSpace(claims.Role))
			if !roleMap[userRole] {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"success":false,"error":"forbidden: insufficient permissions"}`))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
