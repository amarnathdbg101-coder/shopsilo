// Package controller handler http work.
package controller

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"shopMe/internal/handler/services"
	"shopMe/internal/middleware"
	"shopMe/internal/reuse"

	"github.com/go-chi/chi/v5"
)

type UploadController struct {
	service *services.UploadService
}

func NewUploadController(service *services.UploadService) *UploadController {
	return &UploadController{service: service}
}

// UploadUserAvatar handles uploading user profile image (1 image only)
func (c *UploadController) UploadUserAvatar(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	// Max 5MB parsing limit
	if err := r.ParseMultipartForm(5 * 1024 * 1024); err != nil {
		reuse.Error(w, http.StatusBadRequest, "failed to parse multipart form")
		return
	}

	file, header, err := r.FormFile("avatar")
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, "avatar file is required")
		return
	}
	defer file.Close()

	avatarURL, err := c.service.UploadUserAvatar(r.Context(), claims.UserID, file, header)
	if err != nil {
		if errors.Is(err, reuse.ErrImageTooLarge) || errors.Is(err, reuse.ErrInvalidImageType) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Avatar uploaded successfully", map[string]string{
		"avatar_url": avatarURL,
	})
}

// UploadShopImages handles uploading 1 Logo and up to 2 Promotional Banners
func (c *UploadController) UploadShopImages(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	// Max 10MB parsing limit
	if err := r.ParseMultipartForm(40 * 1024 * 1024); err != nil {
		reuse.Error(w, http.StatusBadRequest, "failed to parse multipart form")
		return
	}

	var logoFile multipart.File
	var logoHeader *multipart.FileHeader

	lf, lh, err := r.FormFile("logo")
	if err == nil {
		logoFile = lf
		logoHeader = lh
		defer logoFile.Close()
	}

	var bannerFiles []multipart.File
	var bannerHeaders []*multipart.FileHeader

	bHeaders := r.MultipartForm.File["banners"]
	if len(bHeaders) == 0 {
		bHeaders = r.MultipartForm.File["banners[]"]
	}
	if len(bHeaders) > 4 {
		reuse.Error(w, http.StatusBadRequest, "cannot upload more than 4 promotional banners")
		return
	}

	for _, bh := range bHeaders {
		bf, err := bh.Open()
		if err != nil {
			reuse.Error(w, http.StatusBadRequest, "failed to read banner file")
			return
		}
		defer bf.Close()
		bannerFiles = append(bannerFiles, bf)
		bannerHeaders = append(bannerHeaders, bh)
	}

	if logoFile == nil && len(bannerFiles) == 0 {
		reuse.Error(w, http.StatusBadRequest, "at least a logo or banners must be provided")
		return
	}

	logoURL, banners, err := c.service.UploadShopImages(
		r.Context(),
		claims.UserID,
		logoFile,
		logoHeader,
		bannerFiles,
		bannerHeaders,
	)
	if err != nil {
		if errors.Is(err, reuse.ErrImageTooLarge) || errors.Is(err, reuse.ErrInvalidImageType) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Shop images uploaded successfully", map[string]interface{}{
		"logo_url": logoURL,
		"banners":  banners,
	})
}

// UploadProductImages handles uploading up to 10 images for a product
func (c *UploadController) UploadProductImages(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	if err := r.ParseMultipartForm(120 * 1024 * 1024); err != nil { // 120MB limit for up to 10 HD images
		reuse.Error(w, http.StatusBadRequest, "failed to parse multipart form: payload too large")
		return
	}

	headers := r.MultipartForm.File["images"]
	if len(headers) == 0 {
		headers = r.MultipartForm.File["images[]"]
	}
	if len(headers) == 0 {
		headers = r.MultipartForm.File["file"]
	}
	if len(headers) == 0 {
		headers = r.MultipartForm.File["files"]
	}
	if len(headers) == 0 {
		headers = r.MultipartForm.File["image"]
	}
	if len(headers) == 0 {
		reuse.Error(w, http.StatusBadRequest, "at least one image is required")
		return
	}
	if len(headers) > 10 {
		headers = headers[:10]
	}

	var files []multipart.File
	for _, h := range headers {
		f, err := h.Open()
		if err != nil {
			reuse.Error(w, http.StatusBadRequest, "failed to read product image")
			return
		}
		defer f.Close()
		files = append(files, f)
	}

	urls, err := c.service.UploadProductImages(r.Context(), claims.UserID, files, headers)
	if err != nil {
		if errors.Is(err, reuse.ErrImageTooLarge) || errors.Is(err, reuse.ErrInvalidImageType) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Product images uploaded successfully", map[string]interface{}{
		"images": urls,
	})
}

// UploadProductVideo handles uploading 1 short compressed product video (max 12MB).
func (c *UploadController) UploadProductVideo(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 14*1024*1024) // 14MB hard request body limit
	if err := r.ParseMultipartForm(14 * 1024 * 1024); err != nil {
		reuse.Error(w, http.StatusBadRequest, "video payload too large (max 12MB)")
		return
	}

	headers := r.MultipartForm.File["video"]
	if len(headers) == 0 {
		headers = r.MultipartForm.File["file"]
	}
	if len(headers) == 0 {
		reuse.Error(w, http.StatusBadRequest, "product video file is required")
		return
	}

	f, err := headers[0].Open()
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, "failed to read product video")
		return
	}
	defer f.Close()

	url, err := c.service.UploadProductVideo(r.Context(), claims.UserID, f, headers[0])
	if err != nil {
		if errors.Is(err, reuse.ErrVideoTooLarge) || errors.Is(err, reuse.ErrInvalidVideoType) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Product video uploaded successfully", map[string]interface{}{
		"video_url": url,
	})
}

// ServeImage proxies and streams public images directly from Cloudflare R2
func (c *UploadController) ServeImage(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "*")
	if key == "" {
		http.NotFound(w, r)
		return
	}

	body, contentType, err := reuse.GetImageStream(key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer body.Close()

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_, _ = io.Copy(w, body)
}
