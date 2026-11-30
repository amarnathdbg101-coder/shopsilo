// Package utils provides helper utilities.
package utils

import (
	"errors"
	"strings"

	"github.com/skip2/go-qrcode"
)

const (
	minQRSize     = 64
	maxQRSize     = 1024
	defaultQRSize = 256
)

var errEmptyQRContent = errors.New("cannot generate QR code for empty content")

// GenerateQRCodePNG generates a PNG byte slice of a QR code for the given content.
// Clamps size between 64px and 1024px to prevent memory DoS allocations.
func GenerateQRCodePNG(content string, size int) ([]byte, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return nil, errEmptyQRContent
	}

	if size <= 0 {
		size = defaultQRSize
	} else if size < minQRSize {
		size = minQRSize
	} else if size > maxQRSize {
		size = maxQRSize
	}

	return qrcode.Encode(trimmed, qrcode.Medium, size)
}
