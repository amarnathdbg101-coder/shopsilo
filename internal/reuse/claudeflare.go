// Package reuse reduce repetition task.
package reuse

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"shopMe/internal/utils"
	"strings"
	"sync"
	"time"

	"github.com/amarnathdbg101-coder/gox/filex"
	"github.com/amarnathdbg101-coder/gox/storagex"
	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/s3"
)

const (
	MaxImageSizeBytes = 10 * 1024 * 1024 // 10MB limit to support large camera HD photos before backend auto-downscales them!
	MaxVideoSizeBytes = 12 * 1024 * 1024 // 12MB strict cap for compressed short product videos (~15-20s)
	magicBytesLen     = 512              // bytes needed by http.DetectContentType
)

var (
	ErrImageTooLarge    = errors.New("image size exceeds maximum allowed 10MB")
	ErrInvalidImageType = errors.New("invalid image format; only JPEG, PNG, and WebP are allowed")
	ErrVideoTooLarge    = errors.New("video size exceeds maximum allowed 12MB; please compress or trim the video")
	ErrInvalidVideoType = errors.New("invalid video format; only MP4, WebM, MOV, and M4V are allowed")
	ErrReadMagicBytes   = errors.New("failed to read image header bytes for format verification")

	// allowedContentTypes is the strict whitelist of MIME types we accept for upload.
	allowedContentTypes = map[string]bool{
		"image/jpeg": true,
		"image/jpg":  true, // non-standard but widely sent by mobile browsers
		"image/png":  true,
		"image/webp": true,
	}

	allowedVideoContentTypes = map[string]bool{
		"video/mp4":       true,
		"video/webm":      true,
		"video/quicktime": true,
		"video/x-m4v":     true,
	}

	r2Once         sync.Once
	cachedR2Client *s3.S3

	storageOnce   sync.Once
	cachedStorage storagex.Client

	// cachedCfg avoids calling utils.MustLoad() on every function entry.
	// MustLoad() itself caches via sync.Once, but storing a local pointer
	// avoids even the function-call overhead on the hot path.
	cfgOnce   sync.Once
	cachedCfg utils.Config
)

// getCfg returns the singleton cached config — zero overhead after first call.
func getCfg() utils.Config {
	cfgOnce.Do(func() {
		cachedCfg, _ = utils.MustLoad()
	})
	return cachedCfg
}

// GetStorageClient initializes and returns the unified storagex client (Local or S3/R2).
func GetStorageClient() storagex.Client {
	storageOnce.Do(func() {
		cfg := getCfg()
		if cfg.Endpoint != "" && cfg.Bucket != "" {
			s3Client, err := storagex.NewS3Storage(storagex.S3Config{
				Endpoint:        cfg.Endpoint,
				Region:          "auto",
				Bucket:          cfg.Bucket,
				AccessKeyID:     cfg.AccessKey,
				SecretAccessKey: cfg.SecretKey,
				PublicURL:       cfg.PublicURL,
			})
			if err == nil {
				cachedStorage = s3Client
				return
			}
		}
		cachedStorage, _ = storagex.NewLocalStorage("./uploads", cfg.PublicURL)
	})
	return cachedStorage
}

// NewR2Client returns a singleton S3-compatible client for Cloudflare R2.
func NewR2Client() *s3.S3 {
	r2Once.Do(func() {
		cfg := getCfg()
		sess := session.Must(session.NewSession(&aws.Config{
			Region:   aws.String("auto"),
			Endpoint: aws.String(cfg.Endpoint),
			Credentials: credentials.NewStaticCredentials(
				cfg.AccessKey,
				cfg.SecretKey,
				"",
			),
		}))
		cachedR2Client = s3.New(sess)
	})
	return cachedR2Client
}

// cryptoRandInt generates a cryptographically secure random int in [min, max).
func cryptoRandInt(min, max int) int {
	diff := max - min
	if diff <= 0 {
		return min
	}
	var buf [8]byte
	_, err := rand.Read(buf[:])
	if err != nil {
		return min + int(time.Now().UnixNano()%int64(diff))
	}
	n := binary.LittleEndian.Uint64(buf[:])
	return min + int(n%uint64(diff))
}

// generateKey builds a collision-free object key: folder/timestamp_random.ext
func generateKey(folder, ext string) string {
	randomSuffix := cryptoRandInt(100000, 1000000)
	filename := fmt.Sprintf("%d_%d%s", time.Now().UnixNano(), randomSuffix, ext)
	return fmt.Sprintf("%s/%s", strings.Trim(folder, "/"), filename)
}

// buildPublicURL constructs the accessible URL for a stored object.
func buildPublicURL(cfg utils.Config, key string) string {
	if cfg.PublicURL != "" && !strings.Contains(cfg.PublicURL, ".r2.dev") {
		return fmt.Sprintf("%s/%s", strings.TrimRight(cfg.PublicURL, "/"), key)
	}
	return fmt.Sprintf("/images/%s", key)
}

// normalizeContentType cleans up raw Content-Type.
func normalizeContentType(raw string) string {
	ct := raw
	if idx := strings.Index(ct, ";"); idx != -1 {
		ct = ct[:idx]
	}
	ct = strings.ToLower(strings.TrimSpace(ct))

	switch ct {
	case "image/x-png":
		return "image/png"
	case "image/pjpeg":
		return "image/jpeg"
	default:
		return ct
	}
}

// stripKeyPrefixes removes /images/ and bucket-name/ prefixes from an object key.
func stripKeyPrefixes(raw, bucket string) string {
	key := strings.TrimPrefix(raw, "/")
	key = strings.TrimPrefix(key, "images/")
	prefix := bucket + "/"
	if strings.HasPrefix(key, prefix) {
		key = strings.TrimPrefix(key, prefix)
	}
	return key
}

// UploadImage uploads an image using storagex with automatic compression & optimization.
func UploadImage(file multipart.File, header *multipart.FileHeader, folder string) (string, error) {
	return UploadImageWithContext(context.Background(), file, header, folder)
}

func UploadImageWithContext(ctx context.Context, file multipart.File, header *multipart.FileHeader, folder string) (string, error) {
	if header.Size > MaxImageSizeBytes {
		return "", ErrImageTooLarge
	}

	contentType := normalizeContentType(header.Header.Get("Content-Type"))

	headerBuf := make([]byte, magicBytesLen)
	n, err := file.Read(headerBuf)
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("%w: %v", ErrReadMagicBytes, err)
	}
	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		return "", fmt.Errorf("failed to rewind file after magic bytes read: %w", seekErr)
	}

	if n > 0 {
		detectedType := normalizeContentType(http.DetectContentType(headerBuf[:n]))
		if contentType == "" || contentType == "application/octet-stream" {
			contentType = detectedType
		}
		if !allowedContentTypes[detectedType] {
			return "", ErrInvalidImageType
		}
	}

	if !allowedContentTypes[contentType] {
		return "", ErrInvalidImageType
	}

	compressedBytes, optimizedType, compErr := CompressImage(file, contentType)
	if compErr != nil || len(compressedBytes) == 0 {
		if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
			return "", fmt.Errorf("failed to rewind file after compression fallback: %w", seekErr)
		}
		compressedBytes = nil
	}

	var uploadBody io.ReadSeeker
	uploadContentType := contentType

	if len(compressedBytes) > 0 {
		uploadBody = bytes.NewReader(compressedBytes)
		uploadContentType = optimizedType
	} else {
		uploadBody = file
	}

	safeFilename := filex.SanitizeFilename(header.Filename)
	ext := filepath.Ext(safeFilename)
	if ext == "" {
		ext = ".jpg"
	}
	if uploadContentType == "image/jpeg" && (ext == ".png" || ext == ".webp") {
		ext = ".jpg"
	}

	key := generateKey(folder, ext)
	cfg := getCfg()
	store := GetStorageClient()

	_, err = store.Put(ctx, key, uploadBody, storagex.WithContentType(uploadContentType))
	if err != nil {
		return "", fmt.Errorf("failed to upload image to storage: %w", err)
	}

	return buildPublicURL(cfg, key), nil
}

// UploadVideo validates and uploads a short product video using storagex.
func UploadVideo(file multipart.File, header *multipart.FileHeader, folder string) (string, error) {
	return UploadVideoWithContext(context.Background(), file, header, folder)
}

func UploadVideoWithContext(ctx context.Context, file multipart.File, header *multipart.FileHeader, folder string) (string, error) {
	if header.Size > MaxVideoSizeBytes {
		return "", ErrVideoTooLarge
	}

	headerBuf := make([]byte, magicBytesLen)
	n, err := file.Read(headerBuf)
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("%w: %v", ErrReadMagicBytes, err)
	}
	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		return "", fmt.Errorf("failed to rewind video after magic bytes read: %w", seekErr)
	}

	contentType := normalizeContentType(header.Header.Get("Content-Type"))
	safeFilename := filex.SanitizeFilename(header.Filename)
	ext := strings.ToLower(filepath.Ext(safeFilename))

	isMP4Magic := n >= 8 && string(headerBuf[4:8]) == "ftyp"
	isWebMMagic := n >= 4 && headerBuf[0] == 0x1A && headerBuf[1] == 0x45 && headerBuf[2] == 0xDF && headerBuf[3] == 0xA3

	if isMP4Magic {
		if ext == ".mov" {
			contentType = "video/quicktime"
		} else {
			contentType = "video/mp4"
		}
	} else if isWebMMagic {
		contentType = "video/webm"
	} else if !allowedVideoContentTypes[contentType] {
		return "", ErrInvalidVideoType
	}

	if ext == "" {
		if contentType == "video/webm" {
			ext = ".webm"
		} else if contentType == "video/quicktime" {
			ext = ".mov"
		} else {
			ext = ".mp4"
		}
	}

	key := generateKey(folder, ext)
	cfg := getCfg()
	store := GetStorageClient()

	_, err = store.Put(ctx, key, file, storagex.WithContentType(contentType))
	if err != nil {
		return "", fmt.Errorf("failed to upload video to storage: %w", err)
	}

	return buildPublicURL(cfg, key), nil
}

// GetImageStream fetches an object stream using storagex.
func GetImageStream(key string) (io.ReadCloser, string, error) {
	return GetImageStreamWithContext(context.Background(), key)
}

func GetImageStreamWithContext(ctx context.Context, key string) (io.ReadCloser, string, error) {
	cfg := getCfg()
	store := GetStorageClient()

	cleanKey := stripKeyPrefixes(key, cfg.Bucket)

	rc, err := store.Get(ctx, cleanKey)
	if err != nil {
		return nil, "", err
	}

	return rc, "image/jpeg", nil
}

// DeleteImage removes an object using storagex.
func DeleteImage(imageURL string) error {
	return DeleteImageWithContext(context.Background(), imageURL)
}

func DeleteImageWithContext(ctx context.Context, imageURL string) error {
	if imageURL == "" {
		return nil
	}

	u, err := url.Parse(imageURL)
	if err != nil {
		log.Printf("[WARN] DeleteImage: ignoring malformed URL %q: %v", imageURL, err)
		return nil
	}

	cfg := getCfg()
	path := stripKeyPrefixes(u.Path, cfg.Bucket)

	if path == "" {
		return nil
	}

	store := GetStorageClient()
	return store.Delete(ctx, path)
}

// UploadBytes uploads raw image bytes using storagex.
func UploadBytes(data []byte, contentType, folder, ext string) (string, error) {
	return UploadBytesWithContext(context.Background(), data, contentType, folder, ext)
}

func UploadBytesWithContext(ctx context.Context, data []byte, contentType, folder, ext string) (string, error) {
	if len(data) == 0 {
		return "", errors.New("cannot upload empty data")
	}

	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}

	key := generateKey(folder, ext)
	cfg := getCfg()
	store := GetStorageClient()

	_, err := store.PutBytes(ctx, key, data, storagex.WithContentType(contentType))
	if err != nil {
		return "", fmt.Errorf("failed to upload image bytes to storage: %w", err)
	}

	return buildPublicURL(cfg, key), nil
}
