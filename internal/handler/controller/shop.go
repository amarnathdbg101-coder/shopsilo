// Package controller handler http work.
package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/model"
	"shopMe/internal/handler/services"
	"shopMe/internal/middleware"
	"shopMe/internal/reuse"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

type ShopController struct {
	service *services.ShopService
}

func NewShopController(service *services.ShopService) *ShopController {
	return &ShopController{
		service: service,
	}
}

// Create handles shop onboarding (Protected - Customer/Owner)
func (c *ShopController) Create(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var input dto.CreateShopRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	clientIP := middleware.ExtractClientIP(r)
	userAgent := r.UserAgent()
	deviceFP := r.Header.Get("X-Device-Fingerprint")

	res, err := c.service.CreateShop(r.Context(), claims.UserID, claims.Email, clientIP, userAgent, deviceFP, input)
	if err != nil {
		if errors.Is(err, services.ErrRestrictedRegistration) {
			reuse.Error(w, http.StatusForbidden, err.Error())
			return
		}
		if errors.Is(err, services.ErrUserAlreadyHasShop) {
			reuse.Error(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, services.ErrSlugAlreadyTaken) {
			reuse.Error(w, http.StatusConflict, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Created(w, "Shop created successfully and account upgraded to shop role", res)
}

// GetMyShop handles retrieving current user's shop (Protected - Owner)
func (c *ShopController) GetMyShop(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	shop, err := c.service.GetMyShop(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Shop retrieved successfully", shop)
}

// ListMyBranches retrieves all branch outlets owned by the authenticated merchant (Protected - Shop)
func (c *ShopController) ListMyBranches(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	shops, err := c.service.ListUserShops(r.Context(), claims.UserID)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Branch outlets retrieved successfully", shops)
}

// UpdateMyShop handles updating current user's shop (Protected - Owner)
func (c *ShopController) UpdateMyShop(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var input dto.UpdateShopRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	updatedShop, err := c.service.UpdateMyShop(r.Context(), claims.UserID, input)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		if errors.Is(err, services.ErrSlugAlreadyTaken) {
			reuse.Error(w, http.StatusConflict, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Shop updated successfully", updatedShop)
}

// ToggleStatus handles toggling shop open/close status (Protected - Owner)
func (c *ShopController) ToggleStatus(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var input struct {
		IsOpen *bool `json:"is_open"`
	}
	targetIsOpen := false
	hasExplicitInput := false

	if r.Body != nil {
		bodyBytes, err := io.ReadAll(r.Body)
		if err == nil && len(bodyBytes) > 0 {
			if err := json.Unmarshal(bodyBytes, &input); err == nil && input.IsOpen != nil {
				targetIsOpen = *input.IsOpen
				hasExplicitInput = true
			}
		}
	}

	if !hasExplicitInput {
		// Auto-toggle: retrieve current shop and invert is_open
		currentShop, err := c.service.GetMyShop(r.Context(), claims.UserID)
		if err != nil {
			if errors.Is(err, services.ErrShopNotFound) {
				reuse.Error(w, http.StatusNotFound, "shop not found")
				return
			}
			reuse.Error(w, http.StatusInternalServerError, err.Error())
			return
		}
		targetIsOpen = !currentShop.IsOpen
	}

	updatedShop, err := c.service.ToggleShopStatus(r.Context(), claims.UserID, targetIsOpen)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	message := "Shop status set to closed"
	if updatedShop.IsOpen {
		message = "Shop status set to open"
	}

	reuse.Success(w, message, updatedShop)
}

// DeleteMyShop handles closing/deleting shop and reverting role (Protected - Owner)
func (c *ShopController) DeleteMyShop(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	newToken, err := c.service.DeleteMyShop(r.Context(), claims.UserID, claims.Email)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Shop placed in 30-day quarantine vault. Account reverted to customer role.", map[string]string{
		"access_token": newToken,
	})
}

// RestoreMyShop handles 30-day quarantine vault shop restoration (Protected - Owner)
func (c *ShopController) RestoreMyShop(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	newToken, err := c.service.RestoreMyShop(r.Context(), claims.UserID, claims.Email)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "no shop found in quarantine vault")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Shop restored successfully from 30-day vault", map[string]string{
		"access_token": newToken,
	})
}

// List handles searching, filtering by geo location / city / pincode, and paginating shops (Public)
func (c *ShopController) List(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	search := query.Get("q")
	if search == "" {
		search = query.Get("search")
	}
	category := query.Get("category")
	city := query.Get("city")
	pincode := query.Get("pincode")

	radStr := query.Get("radius_km")
	if radStr == "" {
		radStr = query.Get("radius")
	}
	isAllIndia := strings.EqualFold(query.Get("all_india"), "true") ||
		strings.EqualFold(radStr, "all") ||
		strings.EqualFold(radStr, "all_india") ||
		radStr == "0"

	var lat, lng, radius *float64
	if !isAllIndia {
		geo, err := reuse.ParseAndValidateGeoParams(query.Get("lat"), query.Get("lng"), radStr, 5.0, 0.5, 50.0)
		if err != nil {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		if geo.HasGeo {
			lat = geo.Lat
			lng = geo.Lng
			radius = geo.RadiusKm
		}
	}

	page, _ := strconv.Atoi(query.Get("page"))
	if page < 1 {
		page = 1
	}

	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 10
	}

	filter := dto.ShopFilter{
		Search:   search,
		Category: category,
		City:     city,
		Pincode:  pincode,
		Lat:      lat,
		Lng:      lng,
		RadiusKm: radius,
		Page:     page,
		Limit:    limit,
	}

	result, err := c.service.ListShops(r.Context(), filter)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	for _, s := range result.Shops {
		sanitizePublicShop(s)
	}
	reuse.Success(w, "Shops retrieved successfully", result)
}

// sanitizePublicShop strips internal owner/compliance fields from public shop responses.
func sanitizePublicShop(s *model.Shop) {
	if s == nil {
		return
	}
	s.UserID = ""
	s.GSTIN = ""
	s.FlaggedCount = 0
	s.SuspensionReason = ""
}

// GetByID handles retrieving a single shop by ID (Public)
func (c *ShopController) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		reuse.Error(w, http.StatusBadRequest, "shop id is required")
		return
	}

	shop, err := c.service.GetShopByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	sanitizePublicShop(shop)
	reuse.Success(w, "Shop retrieved successfully", shop)
}

// GetBySlug handles retrieving a single shop by its SEO slug (Public)
func (c *ShopController) GetBySlug(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		reuse.Error(w, http.StatusBadRequest, "shop slug is required")
		return
	}

	shop, err := c.service.GetShopBySlug(r.Context(), slug)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	sanitizePublicShop(shop)
	reuse.Success(w, "Shop retrieved successfully", shop)
}

// GetShopQR generates and serves a scannable PNG QR code for a shop by slug (Public)
func (c *ShopController) GetShopQR(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		reuse.Error(w, http.StatusBadRequest, "shop slug is required")
		return
	}

	pngBytes, err := c.service.GenerateShopQRCode(r.Context(), slug)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s-qr.png"`, slug))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}

// GetMyShopQR generates and serves a scannable PNG QR code for the authenticated shop owner (Protected)
func (c *ShopController) GetMyShopQR(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	pngBytes, err := c.service.GenerateMyShopQRCode(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Disposition", `inline; filename="my-shop-qr.png"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}

// GetShopStandeePDF generates and downloads a printable A5 counter standee PDF for a shop by slug (Public)
func (c *ShopController) GetShopStandeePDF(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		reuse.Error(w, http.StatusBadRequest, "shop slug is required")
		return
	}

	pdfBytes, err := c.service.GenerateShopStandeePDF(r.Context(), slug)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-counter-standee.pdf"`, slug))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdfBytes)
}

// GetAndroidAppVersion returns current Android Merchant App version & download URL
func (c *ShopController) GetAndroidAppVersion(w http.ResponseWriter, r *http.Request) {
	reuse.Success(w, "Android merchant app version retrieved", map[string]interface{}{
		"platform":     "android",
		"version":      "2.1.0",
		"version_code": 2100,
		"url":          "https://play.google.com/store/apps/details?id=in.shopsilo.merchant",
		"apk_url":      "https://api.shopsilo.in/downloads/ShopSilo_Merchant_v2.1.0.apk",
		"changelog":    "Voice-to-bill POS engine, 10-sec counter pickup PIN pass, and Shorebird instant OTA code push support.",
		"mandatory":    false,
	})
}

// GetWindowsAppVersion returns current Windows Desktop Counter POS version & setup URL for auto_updater
func (c *ShopController) GetWindowsAppVersion(w http.ResponseWriter, r *http.Request) {
	reuse.Success(w, "Windows desktop POS version retrieved", map[string]interface{}{
		"platform":  "windows",
		"version":   "2.1.0",
		"url":       "https://api.shopsilo.in/downloads/ShopSilo_POS_Setup_v2.1.0.exe",
		"changelog": "High-speed Bluetooth thermal printer engine, split-payment billing, and EOD P&L PDF generator.",
		"pub_date":  "2026-11-14T10:00:00Z",
		"mandatory": false,
	})
}

// GetAppVersionByPlatform handles dynamic version inquiries per platform
func (c *ShopController) GetAppVersionByPlatform(w http.ResponseWriter, r *http.Request) {
	platform := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "platform")))
	if platform == "windows" {
		c.GetWindowsAppVersion(w, r)
		return
	}
	c.GetAndroidAppVersion(w, r)
}

// GetMyShopStandeePDF generates and downloads a printable A5 counter standee PDF for the authenticated shop owner (Protected)
func (c *ShopController) GetMyShopStandeePDF(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	pdfBytes, err := c.service.GenerateMyShopStandeePDF(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="my-shop-counter-standee.pdf"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdfBytes)
}

// GetDailyDigest returns today's aggregated retail overview (Protected - Shop)
func (c *ShopController) GetDailyDigest(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	digest, err := c.service.GetDailyDigest(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Daily retail digest retrieved successfully", digest)
}

// GetMerchantDashboard returns the consolidated dukandar overview in 1 single HTTP call (Protected - Shop)
func (c *ShopController) GetMerchantDashboard(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	dashboard, err := c.service.GetMerchantDashboard(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Merchant dashboard data retrieved successfully", dashboard)
}

// GetHomeFeed returns the consolidated customer storefront feed in 1 single HTTP call (Public)
func (c *ShopController) GetHomeFeed(w http.ResponseWriter, r *http.Request) {
	geo, err := reuse.ParseAndValidateGeoParams(r.URL.Query().Get("lat"), r.URL.Query().Get("lng"), "", 10.0, 0.5, 30.0)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	var lat, lng *float64
	if geo.HasGeo {
		lat = geo.Lat
		lng = geo.Lng
	}

	city := r.URL.Query().Get("city")
	limitShops := 6
	if limitStr := r.URL.Query().Get("limit_shops"); limitStr != "" {
		if val, err := strconv.Atoi(limitStr); err == nil && val > 0 {
			limitShops = val
		}
	}
	limitProducts := 20
	if limitStr := r.URL.Query().Get("limit_products"); limitStr != "" {
		if val, err := strconv.Atoi(limitStr); err == nil && val > 0 {
			limitProducts = val
		}
	}

	feed, err := c.service.GetHomeFeed(r.Context(), lat, lng, city, limitShops, limitProducts)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Customer home feed retrieved successfully", feed)
}

// GenerateDynamicSitemapXML serves dynamic XML sitemap with all active shops and core URLs for search engine crawlers
func (c *ShopController) GenerateDynamicSitemapXML(w http.ResponseWriter, r *http.Request) {
	if c.service == nil {
		reuse.Error(w, http.StatusInternalServerError, "shop service unavailable")
		return
	}
	result, err := c.service.ListShops(r.Context(), dto.ShopFilter{
		Limit: 5000,
	})
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, "Failed to generate sitemap")
		return
	}

	var sb strings.Builder
	sb.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	sb.WriteString("<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n")

	// Core marketing URLs
	coreUrls := []struct {
		loc      string
		priority string
		change   string
	}{
		{"https://shopsilo.in/", "1.0", "daily"},
		{"https://shopsilo.in/explore", "0.9", "daily"},
		{"https://shopsilo.in/deals", "0.9", "daily"},
		{"https://shopsilo.in/khata", "0.8", "daily"},
		{"https://shop.shopsilo.in/", "1.0", "daily"},
		{"https://shop.shopsilo.in/register", "0.8", "weekly"},
	}

	for _, u := range coreUrls {
		sb.WriteString("  <url>\n")
		sb.WriteString("    <loc>" + u.loc + "</loc>\n")
		sb.WriteString("    <changefreq>" + u.change + "</changefreq>\n")
		sb.WriteString("    <priority>" + u.priority + "</priority>\n")
		sb.WriteString("  </url>\n")
	}

	// Dynamic store profile URLs
	if result != nil && result.Shops != nil {
		for _, s := range result.Shops {
			if s.Slug != "" {
				sb.WriteString("  <url>\n")
				sb.WriteString("    <loc>https://shopsilo.in/shop/" + s.Slug + "</loc>\n")
				sb.WriteString("    <changefreq>daily</changefreq>\n")
				sb.WriteString("    <priority>0.9</priority>\n")
				sb.WriteString("  </url>\n")
			}
		}
	}

	sb.WriteString("</urlset>\n")

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(sb.String()))
}
