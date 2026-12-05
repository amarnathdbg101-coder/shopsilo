package reuse

import (
	"encoding/json"
	"net/http"
	"strings"
)

type Response struct {
	Success bool        `json:"success"`
	Message string      `json:"message,omitempty"`
	Data    interface{} `json:"data,omitempty"`
	Error   string      `json:"error,omitempty"`
}

// SanitizeError masks raw database driver, connection, and internal query syntax leaks.
func SanitizeError(err string, status int) string {
	if err == "" {
		return ""
	}
	lower := strings.ToLower(err)

	// OWASP Information Leakage Protection:
	// Prevent PostgreSQL driver/connection/schema leaks across all error responses
	if strings.Contains(lower, "pgx:") || strings.Contains(lower, "sql:") || strings.Contains(lower, "pq:") ||
		strings.Contains(lower, "sqlstate") || strings.Contains(lower, "relation \"") || strings.Contains(lower, "column \"") ||
		strings.Contains(lower, "invalid input syntax") || strings.Contains(lower, "violates not-null") ||
		strings.Contains(lower, "violates check constraint") || strings.Contains(lower, "no rows in result set") ||
		strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "dial tcp") ||
		strings.Contains(lower, "connection refused") || strings.Contains(lower, "password") ||
		strings.Contains(lower, "syntax error at or near") || strings.Contains(lower, "driver:") ||
		strings.Contains(lower, "violates foreign key constraint") || strings.Contains(lower, "violates unique constraint") ||
		(status == http.StatusInternalServerError && strings.Contains(lower, "failed to ")) {
		if status == http.StatusInternalServerError {
			return "An internal server error occurred. Please try again later."
		}
		if strings.Contains(lower, "unique constraint") || strings.Contains(lower, "duplicate key") {
			return "A record with these unique details already exists."
		}
		if strings.Contains(lower, "foreign key") {
			return "Cannot complete action because dependent records exist."
		}
		return "Invalid request data or server processing error."
	}

	return err
}

// JSON writes a JSON response with RFC 8259 charset header.
func JSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func Success(w http.ResponseWriter, msg string, data interface{}) {
	JSON(w, http.StatusOK, Response{Success: true, Message: msg, Data: data})
}

func Created(w http.ResponseWriter, msg string, data interface{}) {
	JSON(w, http.StatusCreated, Response{Success: true, Message: msg, Data: data})
}

func Error(w http.ResponseWriter, status int, err string) {
	cleanErr := SanitizeError(err, status)
	JSON(w, status, Response{Success: false, Error: cleanErr})
}

func Message(w http.ResponseWriter, status int, msg string) {
	JSON(w, status, Response{Success: true, Message: msg})
}
