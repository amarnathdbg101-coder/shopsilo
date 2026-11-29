package reuse

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	_ "image/gif" // register GIF decoder so image.Decode can read GIFs
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"sync"
)

const (
	// MaxDimension keeps product packaging details sharp while bounding upload size.
	MaxDimension = 2560

	// JPEGCompressionQuality defines the JPEG compression quality (1-100).
	JPEGCompressionQuality = 92

	// defaultBase64MaxDim is the fallback maxDim for CompressBase64Image.
	defaultBase64MaxDim = 1024

	// defaultBase64Quality is the fallback quality for CompressBase64Image.
	defaultBase64Quality = 92
)

// reusable buffer pool — avoids per-request heap allocation for the encode buffer.
// Each JPEG/PNG encode writes into a pooled bytes.Buffer, which is returned after use.
var bufPool = sync.Pool{
	New: func() any {
		// Pre-allocate 128 KB — a typical compressed product image is 60-200 KB,
		// so this avoids most grow-copy cycles inside bytes.Buffer.
		b := bytes.NewBuffer(make([]byte, 0, 128*1024))
		return b
	},
}

// getBuf fetches a reset buffer from the pool.
func getBuf() *bytes.Buffer {
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

// putBuf returns a buffer to the pool.
// Caps at 1 MB to prevent a single giant image from pinning memory forever.
func putBuf(buf *bytes.Buffer) {
	if buf.Cap() <= 1<<20 {
		bufPool.Put(buf)
	}
	// else: let GC reclaim oversized buffers
}

// CompressImage reads an image stream, resizes it if it exceeds MaxDimension,
// compresses it using optimal encoding, and returns the compressed bytes and resulting MIME type.
// If decoding fails (e.g. unsupported format), it returns the original bytes untouched without error.
func CompressImage(r io.Reader, contentType string) ([]byte, string, error) {
	origBytes, err := io.ReadAll(r)
	if err != nil {
		return nil, "", err
	}

	cleanType := strings.ToLower(strings.TrimSpace(contentType))

	// Attempt to decode the image
	img, format, err := image.Decode(bytes.NewReader(origBytes))
	if err != nil {
		// Fallback: If decode fails, return original data safely
		return origBytes, cleanType, nil
	}

	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()

	// Avoid a second lossy JPEG encode when the client has already prepared a
	// high-resolution image within the storage limit.
	if format == "jpeg" && width <= MaxDimension && height <= MaxDimension {
		return origBytes, "image/jpeg", nil
	}

	// Downscale if larger than MaxDimension (preserving aspect ratio)
	img = downscaleIfNeeded(img, width, height, MaxDimension)

	// Encode with optimal compression based on format
	buf := getBuf()
	outContentType := cleanType

	switch {
	case format == "png":
		// If PNG has no transparency, encode to JPEG for massive size reduction (often 80-90% smaller)
		if isOpaque(img) {
			err = jpeg.Encode(buf, img, &jpeg.Options{Quality: JPEGCompressionQuality})
			outContentType = "image/jpeg"
		} else {
			enc := png.Encoder{CompressionLevel: png.BestCompression}
			err = enc.Encode(buf, img)
			outContentType = "image/png"
		}
	default:
		// Default to high-quality compressed JPEG (for jpeg, webp, gif, etc.)
		err = jpeg.Encode(buf, img, &jpeg.Options{Quality: JPEGCompressionQuality})
		outContentType = "image/jpeg"
	}

	if err != nil {
		// Fallback to original bytes if encoding encounters an unexpected error
		putBuf(buf)
		return origBytes, cleanType, nil
	}

	compressedBytes := make([]byte, buf.Len())
	copy(compressedBytes, buf.Bytes())
	putBuf(buf)

	// If compressed version happens to be larger than original, preserve the smaller original
	if len(compressedBytes) >= len(origBytes) {
		return origBytes, cleanType, nil
	}

	return compressedBytes, outContentType, nil
}

// downscaleIfNeeded resizes the image if width or height exceeds maxDim.
// Returns the original image untouched if no scaling is needed.
func downscaleIfNeeded(img image.Image, width, height, maxDim int) image.Image {
	if width <= maxDim && height <= maxDim {
		return img
	}

	targetWidth, targetHeight := fitDimensions(width, height, maxDim)

	resized := image.NewRGBA(image.Rect(0, 0, targetWidth, targetHeight))
	bilinearScale(resized, img)
	return resized
}

// fitDimensions calculates target dimensions that fit within maxDim while preserving aspect ratio.
// Guarantees minimum 1px on each axis.
func fitDimensions(width, height, maxDim int) (int, int) {
	var targetWidth, targetHeight int

	if width > height {
		targetWidth = maxDim
		targetHeight = int(float64(height) * (float64(maxDim) / float64(width)))
	} else {
		targetHeight = maxDim
		targetWidth = int(float64(width) * (float64(maxDim) / float64(height)))
	}

	if targetWidth < 1 {
		targetWidth = 1
	}
	if targetHeight < 1 {
		targetHeight = 1
	}

	return targetWidth, targetHeight
}

// isOpaque checks whether the entire image is opaque (no alpha transparency).
// Uses the fast-path Opaque() method on concrete image types (NRGBA, RGBA, Paletted, etc.)
// before falling back to per-pixel scanning.
func isOpaque(img image.Image) bool {
	// Fast path: many concrete image types implement Opaque() — O(1) or O(n) but
	// optimized in stdlib with direct slice access, much faster than img.At().
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}

	// Slow fallback: per-pixel alpha scan
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 0xffff {
				return false
			}
		}
	}
	return true
}

// bilinearScale performs fast, high-quality bilinear scaling from src into dst.
// Writes directly into dst's Pix slice to avoid per-pixel method-call overhead.
func bilinearScale(dst *image.RGBA, src image.Image) {
	dstBounds := dst.Bounds()
	srcBounds := src.Bounds()

	dstW := dstBounds.Dx()
	dstH := dstBounds.Dy()
	srcMinX := srcBounds.Min.X
	srcMinY := srcBounds.Min.Y
	srcMaxX := srcBounds.Max.X
	srcMaxY := srcBounds.Max.Y

	dx := float64(srcBounds.Dx()) / float64(dstW)
	dy := float64(srcBounds.Dy()) / float64(dstH)

	stride := dst.Stride

	for y := 0; y < dstH; y++ {
		srcY := float64(y)*dy + float64(srcMinY)
		yFloor := int(srcY)
		yFrac := srcY - float64(yFloor)
		yNext := yFloor + 1
		if yNext >= srcMaxY {
			yNext = srcMaxY - 1
		}

		rowOffset := (y + dstBounds.Min.Y - dstBounds.Min.Y) * stride

		for x := 0; x < dstW; x++ {
			srcX := float64(x)*dx + float64(srcMinX)
			xFloor := int(srcX)
			xFrac := srcX - float64(xFloor)
			xNext := xFloor + 1
			if xNext >= srcMaxX {
				xNext = srcMaxX - 1
			}

			// Sample 4 source pixels
			r00, g00, b00, a00 := src.At(xFloor, yFloor).RGBA()
			r10, g10, b10, a10 := src.At(xNext, yFloor).RGBA()
			r01, g01, b01, a01 := src.At(xFloor, yNext).RGBA()
			r11, g11, b11, a11 := src.At(xNext, yNext).RGBA()

			// Bilinear interpolation weights
			w00 := (1.0 - xFrac) * (1.0 - yFrac)
			w10 := xFrac * (1.0 - yFrac)
			w01 := (1.0 - xFrac) * yFrac
			w11 := xFrac * yFrac

			// Interpolate and convert from 16-bit [0,65535] to 8-bit [0,255]
			rr := uint8((float64(r00)*w00 + float64(r10)*w10 + float64(r01)*w01 + float64(r11)*w11) / 257.0)
			gg := uint8((float64(g00)*w00 + float64(g10)*w10 + float64(g01)*w01 + float64(g11)*w11) / 257.0)
			bb := uint8((float64(b00)*w00 + float64(b10)*w10 + float64(b01)*w01 + float64(b11)*w11) / 257.0)
			aa := uint8((float64(a00)*w00 + float64(a10)*w10 + float64(a01)*w01 + float64(a11)*w11) / 257.0)

			// Direct Pix slice write — avoids SetRGBA method-call overhead per pixel
			pixIdx := rowOffset + (x+dstBounds.Min.X-dstBounds.Min.X)*4
			dst.Pix[pixIdx+0] = rr
			dst.Pix[pixIdx+1] = gg
			dst.Pix[pixIdx+2] = bb
			dst.Pix[pixIdx+3] = aa
		}
	}
	_ = color.RGBA{} // keep color import
}

// CompressBase64Image decodes a base64 encoded image, resizes it down to maxDim (preserving aspect ratio)
// if larger, and re-encodes it as an optimized JPEG (with specified quality) to drastically reduce
// token consumption in AI multimodal vision models.
// If decoding fails, it returns the original base64 and mime type safely without error.
func CompressBase64Image(rawBase64 string, maxDim int, quality int) (string, string, error) {
	clean := strings.TrimSpace(rawBase64)
	mimeType := "image/jpeg"

	// Parse data URI prefix if present (e.g. "data:image/png;base64,...")
	if idx := strings.Index(clean, ","); idx != -1 {
		prefix := clean[:idx]
		switch {
		case strings.Contains(prefix, "image/png"):
			mimeType = "image/png"
		case strings.Contains(prefix, "image/webp"):
			mimeType = "image/webp"
		case strings.Contains(prefix, "image/gif"):
			mimeType = "image/gif"
		}
		clean = clean[idx+1:]
	}

	clean = strings.TrimSpace(clean)
	if clean == "" {
		return "", "", nil
	}

	// Try standard padding first, then raw (no padding) — covers both variants
	data, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(clean)
		if err != nil {
			return clean, mimeType, nil
		}
	}

	// Attempt to decode the image
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		// Return original safely if format is not supported by standard image package
		return clean, mimeType, nil
	}

	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()

	// Sanitize params with sensible defaults
	if maxDim <= 0 {
		maxDim = defaultBase64MaxDim
	}
	if quality <= 0 || quality > 100 {
		quality = defaultBase64Quality
	}

	// Skip re-encode for already-optimal JPEGs within dimension limit
	if format == "jpeg" && width <= maxDim && height <= maxDim {
		return clean, "image/jpeg", nil
	}

	// Downscale if needed
	img = downscaleIfNeeded(img, width, height, maxDim)

	buf := getBuf()
	err = jpeg.Encode(buf, img, &jpeg.Options{Quality: quality})
	if err != nil {
		putBuf(buf)
		return clean, mimeType, nil
	}

	compressedData := buf.Bytes()

	// If compressed size is larger than original and dimensions didn't change, keep original
	if len(compressedData) >= len(data) && width <= maxDim && height <= maxDim {
		putBuf(buf)
		return clean, mimeType, nil
	}

	encoded := base64.StdEncoding.EncodeToString(compressedData)
	putBuf(buf)

	return encoded, "image/jpeg", nil
}
