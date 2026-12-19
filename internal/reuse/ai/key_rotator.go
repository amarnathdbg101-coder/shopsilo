// Package ai provides thread-safe API key rotation and health tracking for Gemini AI
// backed by github.com/amarnathdbg101-coder/gox/aix.
package ai

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/amarnathdbg101-coder/gox/aix"
)

var (
	ErrNoKeysConfigured = errors.New("no api keys configured for gemini")
	ErrAllKeysExhausted = errors.New("all api keys are currently rate limited or exhausted")
)

// KeyHealth tracks usage, errors, and rate-limit cooldown windows for an API key.
type KeyHealth struct {
	Key               string    `json:"key"`
	ConsecutiveErrors int       `json:"consecutive_errors"`
	IsRateLimited     bool      `json:"is_rate_limited"`
	RateLimitedUntil  time.Time `json:"rate_limited_until"`
	TotalCalls        int64     `json:"total_calls"`
	TotalSuccess      int64     `json:"total_success"`
}

// KeyRotator manages thread-safe round-robin API key rotation and health tracking.
type KeyRotator struct {
	inner  *aix.KeyRotator
	mu     sync.Mutex
	health map[string]*KeyHealth
}

// NewKeyRotator initializes a new key rotator with the given keys.
// Duplicates, empty strings, and quotes are automatically pruned.
func NewKeyRotator(keys []string) *KeyRotator {
	cleanKeys := make([]string, 0, len(keys))
	health := make(map[string]*KeyHealth, len(keys))
	seen := make(map[string]bool, len(keys))

	for _, k := range keys {
		clean := strings.TrimSpace(strings.Trim(k, `"'`))
		if clean != "" && !seen[clean] {
			seen[clean] = true
			cleanKeys = append(cleanKeys, clean)
			health[clean] = &KeyHealth{Key: clean}
		}
	}

	return &KeyRotator{
		inner:  aix.NewKeyRotator(cleanKeys),
		health: health,
	}
}

// HasKeys returns true if there is at least one key configured.
func (r *KeyRotator) HasKeys() bool {
	if r == nil || r.inner == nil {
		return false
	}
	return r.inner.HasKeys()
}

// GetNextKey retrieves the next healthy, non-rate-limited key in round-robin sequence.
// If all keys are rate-limited, returns the key that will recover earliest along with ErrAllKeysExhausted.
func (r *KeyRotator) GetNextKey() (string, error) {
	if r == nil || r.inner == nil {
		return "", ErrNoKeysConfigured
	}
	k, err := r.inner.Next()
	if errors.Is(err, aix.ErrNoProviders) {
		return "", ErrNoKeysConfigured
	}
	if errors.Is(err, aix.ErrAllKeysExhausted) {
		return k, ErrAllKeysExhausted
	}
	if k != "" {
		r.mu.Lock()
		if h, ok := r.health[k]; ok {
			h.TotalCalls++
			h.IsRateLimited = false
		}
		r.mu.Unlock()
	}
	return k, err
}

// MarkRateLimited sets a cooldown period for a key (e.g. after receiving HTTP 429).
func (r *KeyRotator) MarkRateLimited(key string, cooldown time.Duration) {
	if r == nil || r.inner == nil || key == "" {
		return
	}
	r.inner.MarkRateLimited(key, cooldown)
	r.mu.Lock()
	if h, ok := r.health[key]; ok {
		h.IsRateLimited = true
		h.RateLimitedUntil = time.Now().Add(cooldown)
		h.ConsecutiveErrors++
	}
	r.mu.Unlock()
}

// MarkSuccess clears errors on a key after a successful response.
func (r *KeyRotator) MarkSuccess(key string) {
	if r == nil || r.inner == nil || key == "" {
		return
	}
	r.inner.MarkSuccess(key)
	r.mu.Lock()
	if h, ok := r.health[key]; ok {
		h.ConsecutiveErrors = 0
		h.IsRateLimited = false
		h.TotalSuccess++
	}
	r.mu.Unlock()
}

// MarkError records a general error for a key. If error threshold is met, puts key on short cooldown.
func (r *KeyRotator) MarkError(key string) {
	if r == nil || r.inner == nil || key == "" {
		return
	}
	r.mu.Lock()
	h, ok := r.health[key]
	if ok {
		h.ConsecutiveErrors++
		if h.ConsecutiveErrors >= 3 {
			h.IsRateLimited = true
			h.RateLimitedUntil = time.Now().Add(1 * time.Minute)
			r.mu.Unlock()
			r.inner.MarkRateLimited(key, 1*time.Minute)
			return
		}
	}
	r.mu.Unlock()
}

// KeyCount returns total active keys configured.
func (r *KeyRotator) KeyCount() int {
	if r == nil || r.inner == nil {
		return 0
	}
	return r.inner.KeyCount()
}

// ParseCommaList splits a comma-separated string into a clean slice of deduplicated keys.
func ParseCommaList(raw string) []string {
	if raw == "" {
		return []string{}
	}
	rawParts := strings.Split(raw, ",")
	parts := make([]string, 0, len(rawParts))
	seen := make(map[string]bool, len(rawParts))

	for _, p := range rawParts {
		clean := strings.TrimSpace(strings.Trim(p, `"'`))
		if clean != "" && !seen[clean] {
			seen[clean] = true
			parts = append(parts, clean)
		}
	}
	return parts
}
