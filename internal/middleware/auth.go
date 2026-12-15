// Package middleware to reduce repetition code.
package middleware

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"shopMe/internal/reuse"
)

type contextKey string

const ContextKeyUser = contextKey("user")

type Claims struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
	Role   string `json:"role"`
	jwt.RegisteredClaims
}

func extractBearerToken(r *http.Request) (string, bool) {
	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		tokenStr := r.URL.Query().Get("token")
		if tokenStr == "" {
			tokenStr = r.URL.Query().Get("access_token")
		}
		if tokenStr != "" {
			return tokenStr, true
		}
		return "", false
	}

	scheme, tokenStr, ok := strings.Cut(authHeader, " ")
	if !ok || !strings.EqualFold(scheme, "bearer") || tokenStr == "" {
		return "", false
	}
	return tokenStr, true
}

func parseJWTClaims(tokenStr string, secretBytes []byte) (*Claims, error) {
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenStr, claims, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return secretBytes, nil
	})
	if err != nil || !token.Valid {
		return nil, fmt.Errorf("invalid or expired token")
	}
	return claims, nil
}

func writeUnauthorized(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write(body)
}

var (
	errMissingAuthBody = []byte(`{"success":false,"error":"missing authorization header"}`)
	errInvalidAuthBody = []byte(`{"success":false,"error":"invalid authorization header format"}`)
	errInvalidToken    = []byte(`{"success":false,"error":"invalid or expired token"}`)
)

func JWTAuth(secret string) func(http.Handler) http.Handler {
	secretBytes := []byte(secret)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			tokenStr, ok := extractBearerToken(r)
			if !ok {
				if authHeader == "" {
					writeUnauthorized(w, errMissingAuthBody)
				} else {
					writeUnauthorized(w, errInvalidAuthBody)
				}
				return
			}

			claims, err := parseJWTClaims(tokenStr, secretBytes)
			if err != nil {
				writeUnauthorized(w, errInvalidToken)
				return
			}

			ctx := context.WithValue(r.Context(), ContextKeyUser, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// OptionalJWTAuth validates JWT token if present, attaching Claims to request context.
// Allows unauthenticated guest requests to proceed with claims = nil.
func OptionalJWTAuth(secret string) func(http.Handler) http.Handler {
	secretBytes := []byte(secret)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tokenStr, ok := extractBearerToken(r)
			if !ok {
				next.ServeHTTP(w, r)
				return
			}

			if claims, err := parseJWTClaims(tokenStr, secretBytes); err == nil {
				ctx := context.WithValue(r.Context(), ContextKeyUser, claims)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func GetUserFromContext(ctx context.Context) *Claims {
	if claims, ok := ctx.Value(ContextKeyUser).(*Claims); ok {
		return claims
	}
	return nil
}

// RequireUserClaims extracts authenticated user claims from context or writes 401 Unauthorized.
func RequireUserClaims(w http.ResponseWriter, r *http.Request) (*Claims, bool) {
	claims := GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	return claims, true
}

func GenerateToken(userID, email, role, secret string) (string, error) {
	claims := Claims{
		UserID: userID,
		Email:  email,
		Role:   role,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(24 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}
