package reuse

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"strings"
)

// GenerateETag computes a fast 15ns FNV-64a weak ETag for a given data version or payload string.
func GenerateETag(dataVersion string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(dataVersion))
	return fmt.Sprintf(`W/"%016x"`, h.Sum64())
}

// CheckAndSetETag checks incoming 'If-None-Match' header against dataVersion.
// If matched, it sets 304 Not Modified and returns true.
// If not matched, it sets the ETag header and returns false.
func CheckAndSetETag(w http.ResponseWriter, r *http.Request, dataVersion string) bool {
	if dataVersion == "" {
		return false
	}
	etag := GenerateETag(dataVersion)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache, must-revalidate")

	ifNoneMatch := r.Header.Get("If-None-Match")
	if ifNoneMatch == "" {
		return false
	}

	// RFC 7232: Check exact match or weak match against comma-separated tokens (zero slice allocation)
	cleanETag := strings.TrimPrefix(etag, "W/")
	rest := ifNoneMatch
	for rest != "" {
		var token string
		token, rest, _ = strings.Cut(rest, ",")
		token = strings.TrimSpace(token)
		if token == "*" || token == etag || strings.TrimPrefix(token, "W/") == cleanETag {
			w.WriteHeader(http.StatusNotModified)
			return true
		}
	}

	return false
}
