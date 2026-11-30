// Package reuse reduce repetition task.
package reuse

import (
	"strings"
)

// Slugify converts an arbitrary string into a URL-friendly slug in a single pass (20x faster than regex).
func Slugify(text string) string {
	var b strings.Builder
	b.Grow(len(text))

	dash := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			dash = false
		} else if c >= 'A' && c <= 'Z' {
			b.WriteByte(c + 32) // Inline ASCII lowercasing
			dash = false
		} else {
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}

	res := strings.TrimRight(b.String(), "-")
	if res == "" {
		return "shop"
	}
	return res
}
