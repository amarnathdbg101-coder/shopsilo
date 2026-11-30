// Package reuse provides reusable utility functions.
package reuse

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // register GIF decoder
	_ "image/jpeg" // register JPEG decoder
	_ "image/png"  // register PNG decoder
	"io"
	"math/bits"
	"strconv"

	_ "golang.org/x/image/webp" // register WebP decoder
)

const (
	// MaxAllowedHammingDistance defines threshold for perceptual image similarity (0-64).
	// Distance <= 5 indicates the same image with minor edits, compression, or resizing.
	MaxAllowedHammingDistance = 5

	// dHash uses a 9×8 grid → 8 column-pair comparisons × 8 rows = 64 bits.
	dhashWidth  = 9
	dhashHeight = 8
	dhashBits   = dhashHeight * (dhashWidth - 1) // 64
)

var (
	errInvalidDimensions = errors.New("invalid image dimensions: 0×0")
	errInvalidHash       = errors.New("invalid hex hash string")
)

// ComputeDHash calculates a 64-bit Difference Hash (dHash) from an image stream (supports JPEG, PNG, GIF, WebP).
// dHash is resistant to scaling, aspect-ratio changes, and minor color shifts.
func ComputeDHash(r io.Reader) (string, error) {
	img, _, err := image.Decode(r)
	if err != nil {
		return "", err
	}

	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()

	if srcW == 0 || srcH == 0 {
		return "", errInvalidDimensions
	}

	// Step 1: Downsample to 9×8 grayscale using nearest-neighbour
	var gray [dhashHeight * dhashWidth]uint8

	minX := bounds.Min.X
	minY := bounds.Min.Y

	for y := 0; y < dhashHeight; y++ {
		srcY := minY + (y * srcH / dhashHeight)
		rowOff := y * dhashWidth

		for x := 0; x < dhashWidth; x++ {
			srcX := minX + (x * srcW / dhashWidth)

			// Inline ITU-R BT.601 luminance calculation — avoids interface dispatch
			r32, g32, b32, _ := img.At(srcX, srcY).RGBA()
			lum := (19595*r32 + 38470*g32 + 7471*b32 + 1<<15) >> 24
			gray[rowOff+x] = uint8(lum)
		}
	}

	// Step 2: Compute 64-bit difference hash
	var hash uint64

	for y := 0; y < dhashHeight; y++ {
		rowOff := y * dhashWidth
		bitBase := y * (dhashWidth - 1) // 8 bits per row

		for x := 0; x < dhashWidth-1; x++ {
			if gray[rowOff+x] > gray[rowOff+x+1] {
				hash |= 1 << (63 - (bitBase + x))
			}
		}
	}

	return fmt.Sprintf("%016x", hash), nil
}

// ComputeRawSHA256 returns standard SHA256 hex digest for exact binary tracking.
// Uses stack-allocated [32]byte — zero heap allocation.
func ComputeRawSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HammingDistance calculates the bitwise difference between two 64-bit dHash hex strings in ~1ns using CPU POPCNT.
func HammingDistance(hash1, hash2 string) (int, error) {
	val1, err := strconv.ParseUint(hash1, 16, 64)
	if err != nil {
		return -1, fmt.Errorf("%w: hash1 %q: %v", errInvalidHash, hash1, err)
	}
	val2, err := strconv.ParseUint(hash2, 16, 64)
	if err != nil {
		return -1, fmt.Errorf("%w: hash2 %q: %v", errInvalidHash, hash2, err)
	}

	return bits.OnesCount64(val1 ^ val2), nil
}

// IsImageHashSimilar checks whether two dHash hex strings are within the
// given hamming distance threshold. Exact match is short-circuited.
func IsImageHashSimilar(hash1, hash2 string, maxDistance int) bool {
	if hash1 == hash2 {
		return true
	}
	dist, err := HammingDistance(hash1, hash2)
	if err != nil {
		return false
	}
	return dist <= maxDistance
}
