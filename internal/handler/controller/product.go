// Package controller handler http work.
package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/model"
	"shopMe/internal/handler/repository"
	"shopMe/internal/handler/services"
	"shopMe/internal/middleware"
	"shopMe/internal/reuse"

	"github.com/go-chi/chi/v5"
)

type ProductController struct {
	productService *services.ProductService
	shopService    *services.ShopService
}

func NewProductController(
	productService *services.ProductService,
	shopService *services.ShopService,
) *ProductController {
	return &ProductController{
		productService: productService,
		shopService:    shopService,
	}
}

// Create handles creating a new product (Protected - Shop Owner)
func (c *ProductController) Create(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var input dto.CreateProductRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	product, err := c.productService.CreateProduct(r.Context(), claims.UserID, input)
	if err != nil {
		if errors.Is(err, services.ErrShopRequired) {
			reuse.Error(w, http.StatusForbidden, err.Error())
			return
		}
		if errors.Is(err, services.ErrTooManyProductImages) || errors.Is(err, services.ErrInvalidCategory) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, repository.ErrSKUTaken) || errors.Is(err, repository.ErrProductSlugTaken) {
			reuse.Error(w, http.StatusConflict, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Created(w, "Product created successfully", product)
}

// Update handles updating an existing product (Protected - Shop Owner)
func (c *ProductController) Update(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	productID := chi.URLParam(r, "id")
	if productID == "" {
		reuse.Error(w, http.StatusBadRequest, "product id is required")
		return
	}

	var input dto.UpdateProductRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	updated, err := c.productService.UpdateProduct(r.Context(), claims.UserID, productID, input)
	if err != nil {
		if errors.Is(err, repository.ErrProductNotFound) {
			reuse.Error(w, http.StatusNotFound, "product not found")
			return
		}
		if errors.Is(err, services.ErrTooManyProductImages) || errors.Is(err, services.ErrInvalidCategory) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, repository.ErrSKUTaken) {
			reuse.Error(w, http.StatusConflict, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Product updated successfully", updated)
}

// Delete handles deleting a product (Protected - Shop Owner)
func (c *ProductController) Delete(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	productID := chi.URLParam(r, "id")
	if productID == "" {
		reuse.Error(w, http.StatusBadRequest, "product id is required")
		return
	}

	if err := c.productService.DeleteProduct(r.Context(), claims.UserID, productID); err != nil {
		if errors.Is(err, repository.ErrProductNotFound) {
			reuse.Error(w, http.StatusNotFound, "product not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Product deleted successfully", nil)
}

// BatchDelete handles batch deleting multiple products (Protected - Shop Owner)
func (c *ProductController) BatchDelete(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var input dto.BatchDeleteProductsRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	res, err := c.productService.BatchDeleteProducts(r.Context(), claims.UserID, input.ProductIDs)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, res.Message, res)
}

// BatchToggleStatus handles batch activating/deactivating multiple products (Protected - Shop Owner)
func (c *ProductController) BatchToggleStatus(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var input dto.BatchToggleProductStatusRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	res, err := c.productService.BatchToggleProductStatus(r.Context(), claims.UserID, input.ProductIDs, input.IsActive)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, res.Message, res)
}

func sanitizePublicProduct(p *model.Product) {
	if p == nil {
		return
	}
	// Enterprise Privacy Shield: Zero leakage of merchant-only commercial metrics (Rule 15)
	p.CostPrice = 0
	p.UnitProfit = 0
	p.ProfitMarginPct = 0
	p.DefaultReorderPacks = 0
	p.SKU = ""
	if p.Attributes != nil {
		delete(p.Attributes, "cost_price")
		delete(p.Attributes, "costprice")
		delete(p.Attributes, "floor_price")
		delete(p.Attributes, "floorprice")
		delete(p.Attributes, "cogs")
		delete(p.Attributes, "wholesale_price")
		delete(p.Attributes, "purchase_price")
		delete(p.Attributes, "kharid_price")
		delete(p.Attributes, "supplier")
		delete(p.Attributes, "vendor")
		delete(p.Attributes, "dealer")
		delete(p.Attributes, "reorder_point")
		delete(p.Attributes, "barcode")
		delete(p.Attributes, "sku")
		delete(p.Attributes, "internal_id")
	}

	if !p.IsPricePublic {
		p.Price = 0
		p.ComparePrice = 0
		p.MRP = 0
		if p.Attributes != nil {
			delete(p.Attributes, "price")
			delete(p.Attributes, "compare_price")
			delete(p.Attributes, "mrp")
			p.Attributes["is_price_public"] = false
		}
	}
}

// GetByID handles retrieving a single product by UUID (Public)
func (c *ProductController) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		reuse.Error(w, http.StatusBadRequest, "product id is required")
		return
	}

	product, err := c.productService.GetProductByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, repository.ErrProductNotFound) {
			reuse.Error(w, http.StatusNotFound, "product not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	sanitizePublicProduct(product)
	reuse.Success(w, "Product retrieved successfully", product)
}

// GetByBarcode handles retrieving a product by barcode/SKU within the merchant's shop (Protected - Shop Owner)
func (c *ProductController) GetByBarcode(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	barcode := chi.URLParam(r, "barcode")
	barcode = strings.TrimSpace(barcode)
	if barcode == "" {
		reuse.Error(w, http.StatusBadRequest, "barcode is required")
		return
	}

	product, err := c.productService.GetProductByBarcode(r.Context(), claims.UserID, barcode)
	if err != nil {
		if errors.Is(err, repository.ErrProductNotFound) {
			reuse.Error(w, http.StatusNotFound, "product not found for this barcode")
			return
		}
		if errors.Is(err, services.ErrShopRequired) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Product retrieved successfully", services.MapProductToMerchantDTO(product))
}

// GetBySlug handles retrieving a single product by SEO slug (Public)
func (c *ProductController) GetBySlug(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		reuse.Error(w, http.StatusBadRequest, "product slug is required")
		return
	}

	product, err := c.productService.GetProductBySlug(r.Context(), slug)
	if err != nil {
		if errors.Is(err, repository.ErrProductNotFound) {
			reuse.Error(w, http.StatusNotFound, "product not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	sanitizePublicProduct(product)
	reuse.Success(w, "Product retrieved successfully", product)
}

// GetSearchSuggestions handles fast autocomplete product suggestions (Public)
func (c *ProductController) GetSearchSuggestions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		q = r.URL.Query().Get("search")
	}
	shopID := r.URL.Query().Get("shop_id")
	limitStr := r.URL.Query().Get("limit")
	limit := 5
	if l, err := strconv.Atoi(limitStr); err == nil && l > 0 && l <= 10 {
		limit = l
	}

	suggestions, err := c.productService.SuggestProducts(r.Context(), q, shopID, limit)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, "failed to fetch search suggestions")
		return
	}

	reuse.Success(w, "Search suggestions fetched successfully", map[string]interface{}{
		"query":       q,
		"suggestions": suggestions,
	})
}

// List handles searching, filtering, and paginating products (Public)
func (c *ProductController) List(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	search := query.Get("q")
	if search == "" {
		search = query.Get("search")
	}
	categoryID := query.Get("category_id")
	if categoryID == "" {
		categoryID = query.Get("category")
	}
	shopID := query.Get("shop_id")
	sortBy := query.Get("sort_by")

	minPrice, _ := strconv.ParseFloat(query.Get("min_price"), 64)
	maxPrice, _ := strconv.ParseFloat(query.Get("max_price"), 64)

	page, _ := strconv.Atoi(query.Get("page"))
	if page < 1 {
		page = 1
	}

	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 12
	}

	radStr := query.Get("radius_km")
	if radStr == "" {
		radStr = query.Get("radius")
	}
	isAllIndia := strings.EqualFold(query.Get("all_india"), "true") ||
		strings.EqualFold(radStr, "all") ||
		strings.EqualFold(radStr, "all_india") ||
		radStr == "0"

	var lat, lng, radiusKm *float64
	if !isAllIndia {
		geo, err := reuse.ParseAndValidateGeoParams(query.Get("lat"), query.Get("lng"), radStr, 5.0, 0.5, 50.0)
		if err != nil {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		if geo.HasGeo {
			lat = geo.Lat
			lng = geo.Lng
			radiusKm = geo.RadiusKm
		}
	}
	city := query.Get("city")
	barcode := strings.TrimSpace(query.Get("barcode"))
	size := strings.TrimSpace(query.Get("size"))
	color := strings.TrimSpace(query.Get("color"))

	filter := dto.ProductFilter{
		Search:     search,
		Barcode:    barcode,
		CategoryID: categoryID,
		ShopID:     shopID,
		MinPrice:   minPrice,
		MaxPrice:   maxPrice,
		SortBy:     sortBy,
		Page:       page,
		Limit:      limit,
		Lat:        lat,
		Lng:        lng,
		RadiusKm:   radiusKm,
		City:       city,
		Size:       size,
		Color:      color,
	}

	result, err := c.productService.ListProducts(r.Context(), filter)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	for _, p := range result.Products {
		sanitizePublicProduct(p)
	}
	reuse.Success(w, "Products retrieved successfully", result)
}

// ListMyShopProducts handles retrieving all products belonging strictly to the logged-in shop keeper (Protected - Owner)
func (c *ProductController) ListMyShopProducts(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	shop, err := c.shopService.GetMyShop(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you must register a shop first")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	query := r.URL.Query()
	page, _ := strconv.Atoi(query.Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit < 1 {
		limit = 100
	} else if limit > 2000 {
		limit = 2000
	}

	search := query.Get("q")
	if search == "" {
		search = query.Get("search")
	}

	barcode := strings.TrimSpace(query.Get("barcode"))
	filter := dto.ProductFilter{
		ShopID:  shop.ID,
		Barcode: barcode,
		Search:  search,
		CategoryID: func() string {
			if c := query.Get("category_id"); c != "" {
				return c
			}
			return query.Get("category")
		}(),
		SortBy: query.Get("sort_by"),
		Page:   page,
		Limit:  limit,
	}

	result, err := c.productService.ListProducts(r.Context(), filter)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Shop products retrieved successfully", result)
}

// ListByShop handles retrieving all products for a specific shop by slug (Public)
func (c *ProductController) ListByShop(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		reuse.Error(w, http.StatusBadRequest, "shop slug is required")
		return
	}

	shop, err := c.shopService.GetShopBySlug(r.Context(), slug)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	query := r.URL.Query()
	page, _ := strconv.Atoi(query.Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit < 1 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}

	search := query.Get("q")
	if search == "" {
		search = query.Get("search")
	}

	minPrice, _ := strconv.ParseFloat(query.Get("min_price"), 64)
	maxPrice, _ := strconv.ParseFloat(query.Get("max_price"), 64)
	sortBy := query.Get("sort_by")
	if sortBy == "" {
		sortBy = query.Get("sort")
	}

	barcode := strings.TrimSpace(query.Get("barcode"))
	size := strings.TrimSpace(query.Get("size"))
	color := strings.TrimSpace(query.Get("color"))
	filter := dto.ProductFilter{
		ShopID:  shop.ID,
		Barcode: barcode,
		Search:  search,
		CategoryID: func() string {
			if c := query.Get("category_id"); c != "" {
				return c
			}
			return query.Get("category")
		}(),
		MinPrice: minPrice,
		MaxPrice: maxPrice,
		SortBy:   sortBy,
		Page:     page,
		Limit:    limit,
		Size:     size,
		Color:    color,
	}

	result, err := c.productService.ListProducts(r.Context(), filter)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	for _, p := range result.Products {
		sanitizePublicProduct(p)
	}
	reuse.Success(w, "Shop products retrieved successfully", result)
}

// FindNearby searches for in-stock products across nearby shops (Public)
func (c *ProductController) FindNearby(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	radStr := query.Get("radius_km")
	if radStr == "" {
		radStr = query.Get("radius")
	}

	geo, err := reuse.ParseAndValidateGeoParams(query.Get("lat"), query.Get("lng"), radStr, 5.0, 0.5, 50.0)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if !geo.HasGeo {
		reuse.Error(w, http.StatusBadRequest, "latitude (lat) and longitude (lng) are required query parameters")
		return
	}

	lat := *geo.Lat
	lng := *geo.Lng
	radiusKm := *geo.RadiusKm

	page, _ := strconv.Atoi(query.Get("page"))
	limit, _ := strconv.Atoi(query.Get("limit"))
	openNow := query.Get("open_now") == "true" || query.Get("open_now") == "1"

	res, err := c.productService.FindNearbyProducts(
		r.Context(),
		lat, lng, radiusKm,
		func() string {
			if q := query.Get("q"); q != "" {
				return q
			}
			return query.Get("search")
		}(),
		func() string {
			if c := query.Get("category"); c != "" {
				return c
			}
			return query.Get("category_id")
		}(),
		openNow,
		page, limit,
	)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	if res != nil {
		for _, item := range res.Products {
			sanitizeNearbyProductItem(item)
		}
	}
	reuse.Success(w, "Nearby in-stock products retrieved successfully", res)
}

func sanitizeNearbyProductItem(item *dto.NearbyProductItem) {
	if item == nil {
		return
	}
	item.SKU = ""
	if item.Attributes != nil {
		for _, k := range []string{
			"cost_price", "costprice", "floor_price", "floorprice", "cogs",
			"wholesale_price", "purchase_price", "kharid_price",
			"supplier", "vendor", "dealer", "reorder_point",
			"barcode", "sku", "internal_id",
		} {
			delete(item.Attributes, k)
		}
	}
	if !item.IsPricePublic {
		item.Price = 0
		item.ComparePrice = 0
		if item.Attributes != nil {
			delete(item.Attributes, "price")
			delete(item.Attributes, "compare_price")
			delete(item.Attributes, "mrp")
			item.Attributes["is_price_public"] = false
		}
	}
}

// ApplyClearanceMarkdown marks down a slow-moving product and generates a WhatsApp promotional broadcast (Protected - Shop Owner)
func (c *ProductController) ApplyClearanceMarkdown(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	productID := chi.URLParam(r, "id")
	if productID == "" {
		reuse.Error(w, http.StatusBadRequest, "product id is required")
		return
	}

	var input dto.ApplyClearanceMarkdownRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	res, err := c.productService.ApplyClearanceMarkdown(r.Context(), claims.UserID, productID, input)
	if err != nil {
		if errors.Is(err, services.ErrProductNotFound) {
			reuse.Error(w, http.StatusNotFound, "product not found")
			return
		}
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you do not have a registered shop")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Clearance markdown applied and WhatsApp broadcast generated successfully", res)
}

// BulkImport handles batch importing 500+ products via CSV file or JSON array (Protected - Shop Owner)
func (c *ProductController) BulkImport(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	updateExisting := r.URL.Query().Get("update_existing") == "true" ||
		r.URL.Query().Get("upsert") == "true" ||
		r.FormValue("update_existing") == "true"

	contentType := r.Header.Get("Content-Type")

	// 1. Handle multipart CSV file upload
	if strings.Contains(contentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(100 * 1024 * 1024); err != nil { // 100MB limit for lakhs of products
			reuse.Error(w, http.StatusBadRequest, "failed to parse multipart form")
			return
		}

		var file io.ReadCloser
		var fileName string
		for _, key := range []string{"file", "csv", "excel", "data", "upload", "spreadsheet"} {
			if f, header, err := r.FormFile(key); err == nil && f != nil {
				file = f
				if header != nil {
					fileName = header.Filename
				}
				break
			}
		}

		if file != nil {
			defer file.Close()
			res, err := c.productService.BulkImportProductsFromFile(r.Context(), claims.UserID, fileName, file, updateExisting)
			if err != nil {
				if errors.Is(err, services.ErrShopNotFound) {
					reuse.Error(w, http.StatusNotFound, "you must register a shop first")
					return
				}
				reuse.Error(w, http.StatusBadRequest, err.Error())
				return
			}
			reuse.Created(w, "Bulk product import completed successfully", res)
			return
		}
	}

	// 2. Read Request Body
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	defer r.Body.Close()

	trimmed := bytes.TrimSpace(bodyBytes)
	if len(trimmed) == 0 {
		reuse.Error(w, http.StatusBadRequest, "request body cannot be empty")
		return
	}

	// 2.5 Fallback for multipart form where Content-Type was stripped by client/interceptor
	if bytes.HasPrefix(trimmed, []byte("--")) {
		firstLineEnd := bytes.IndexByte(trimmed, '\n')
		if firstLineEnd > 2 {
			boundary := string(bytes.TrimSpace(trimmed[2:firstLineEnd]))
			mr := multipart.NewReader(bytes.NewReader(trimmed), boundary)
			for {
				p, pErr := mr.NextPart()
				if pErr != nil {
					break
				}
				fileName := p.FileName()
				res, err := c.productService.BulkImportProductsFromFile(r.Context(), claims.UserID, fileName, p, updateExisting)
				p.Close()
				if err == nil && res != nil {
					reuse.Created(w, "Bulk product import completed successfully", res)
					return
				}
			}
		}
	}

	// 3. Check if body is raw Excel (.xlsx) or CSV
	isRawExcel := bytes.HasPrefix(trimmed, []byte("PK\x03\x04")) ||
		strings.Contains(contentType, "spreadsheet") ||
		strings.Contains(contentType, "vnd.openxmlformats")

	if isRawExcel {
		res, err := c.productService.BulkImportProductsFromExcel(r.Context(), claims.UserID, bytes.NewReader(bodyBytes), updateExisting)
		if err != nil {
			if errors.Is(err, services.ErrShopNotFound) {
				reuse.Error(w, http.StatusNotFound, "you must register a shop first")
				return
			}
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Created(w, "Bulk product Excel import completed successfully", res)
		return
	}

	// Check if body is raw CSV text (Content-Type: text/csv or begins with plain CSV text)
	isRawCSV := strings.Contains(contentType, "text/csv") ||
		strings.Contains(contentType, "text/plain") ||
		(trimmed[0] != '{' && trimmed[0] != '[') ||
		bytes.HasPrefix(trimmed, []byte{0xEF, 0xBB, 0xBF})

	if isRawCSV {
		res, err := c.productService.BulkImportProductsFromCSV(r.Context(), claims.UserID, bytes.NewReader(bodyBytes), updateExisting)
		if err != nil {
			if errors.Is(err, services.ErrShopNotFound) {
				reuse.Error(w, http.StatusNotFound, "you must register a shop first")
				return
			}
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Created(w, "Bulk product CSV import completed successfully", res)
		return
	}

	// 4. Handle Flexible JSON body (supports numbers as strings, flexible wrappers, etc.)
	items, shouldUpdate, err := parseFlexibleBulkImportJSON(bodyBytes)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if shouldUpdate {
		updateExisting = true
	}

	if len(items) == 0 {
		reuse.Error(w, http.StatusBadRequest, "no valid product rows found in request")
		return
	}

	res, err := c.productService.BulkImportProductsFromJSON(r.Context(), claims.UserID, items, updateExisting)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you must register a shop first")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Created(w, "Bulk product import completed successfully", res)
}

// parseFlexibleBulkImportJSON handles parsing dynamic JSON structures and coerces types cleanly.
func parseFlexibleBulkImportJSON(data []byte) ([]dto.BulkImportProductItem, bool, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	var rawData interface{}
	if err := decoder.Decode(&rawData); err != nil {
		return nil, false, err
	}

	var itemsList []interface{}
	var updateExisting bool = false

	switch v := rawData.(type) {
	case []interface{}:
		itemsList = v
	case map[string]interface{}:
		if ue, ok := v["update_existing"].(bool); ok {
			updateExisting = ue
		}
		if items, ok := v["items"].([]interface{}); ok {
			itemsList = items
		} else if prods, ok := v["products"].([]interface{}); ok {
			itemsList = prods
		} else if d, ok := v["data"].([]interface{}); ok {
			itemsList = d
		}
	}

	if len(itemsList) == 0 {
		return nil, false, errors.New("expected array of products or { items: [...] }")
	}

	result := make([]dto.BulkImportProductItem, 0, len(itemsList))
	for _, raw := range itemsList {
		m, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}

		item := dto.BulkImportProductItem{
			Name:          getMapString(m, "name", "title", "product_name", "item_name", "saman"),
			SKU:           getMapString(m, "sku", "code", "item_code", "product_code"),
			Barcode:       getMapString(m, "barcode", "ean", "upc"),
			Price:         getMapFloat(m, "price", "rate", "selling_price", "saleprice"),
			CostPrice:     getMapFloat(m, "cost_price", "cost", "purchase_price", "buy_price", "wholesale_price"),
			ComparePrice:  getMapFloat(m, "compare_price", "mrp", "original_price", "list_price"),
			StockQuantity: getMapInt(m, "stock_quantity", "stock", "quantity", "qty", "inventory"),
			MinStock:      getMapInt(m, "min_stock", "min_quantity", "threshold", "alert_stock"),
			CategoryName:  getMapString(m, "category_name", "category", "cat", "department"),
			CategoryID:    getMapString(m, "category_id"),
			Unit:          getMapString(m, "unit", "uom", "pack"),
			Description:   getMapString(m, "description", "desc", "details"),
		}

		if item.Name != "" || item.Price > 0 {
			result = append(result, item)
		}
	}

	return result, updateExisting, nil
}

func getMapString(m map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if val, exists := m[k]; exists && val != nil {
			str := strings.TrimSpace(fmt.Sprintf("%v", val))
			if str != "" && str != "<nil>" {
				return str
			}
		}
	}
	return ""
}

func parseProductFilter(r *http.Request) dto.ProductFilter {
	query := r.URL.Query()
	search := query.Get("q")
	if search == "" {
		search = query.Get("search")
	}
	categoryID := query.Get("category_id")
	if categoryID == "" {
		categoryID = query.Get("category")
	}
	shopID := query.Get("shop_id")
	sortBy := query.Get("sort_by")

	minPrice, _ := strconv.ParseFloat(query.Get("min_price"), 64)
	maxPrice, _ := strconv.ParseFloat(query.Get("max_price"), 64)

	page, _ := strconv.Atoi(query.Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 10
	}

	barcode := strings.TrimSpace(query.Get("barcode"))
	return dto.ProductFilter{
		Search:     search,
		Barcode:    barcode,
		CategoryID: categoryID,
		ShopID:     shopID,
		MinPrice:   minPrice,
		MaxPrice:   maxPrice,
		SortBy:     sortBy,
		Page:       page,
		Limit:      limit,
	}
}

// ListCustomerProducts retrieves public products formatted with CustomerProductResponseDTO (Public / Customer).
func (c *ProductController) ListCustomerProducts(w http.ResponseWriter, r *http.Request) {
	filter := parseProductFilter(r)
	filter.IsFeatured = nil

	res, err := c.productService.ListCustomerProducts(r.Context(), filter)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Customer products retrieved successfully", res)
}

// ListMerchantProducts retrieves full shop inventory formatted with MerchantProductResponseDTO (Protected - Shop Owner).
func (c *ProductController) ListMerchantProducts(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	filter := parseProductFilter(r)
	res, err := c.productService.ListMerchantProducts(r.Context(), claims.UserID, filter)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you do not have a registered shop")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Merchant inventory products retrieved successfully", res)
}

// StartProductBackup starts a concurrent background job to export all shop products in CSV, XLSX, or PDF.
func (c *ProductController) StartProductBackup(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req struct {
		Format string `json:"format"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		req.Format = r.URL.Query().Get("format")
	}
	if strings.TrimSpace(req.Format) == "" {
		req.Format = "csv"
	}

	job, err := c.productService.StartProductBackupJob(r.Context(), claims.UserID, req.Format)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you do not have a registered shop")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.JSON(w, http.StatusAccepted, map[string]interface{}{
		"success": true,
		"message": "Product backup started in background",
		"data":    job,
	})
}

// GetProductBackupStatus polls the status of a background product backup job.
func (c *ProductController) GetProductBackupStatus(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	jobID := chi.URLParam(r, "jobId")
	job, err := c.productService.GetProductBackupStatus(claims.UserID, jobID)
	if err != nil {
		reuse.Error(w, http.StatusNotFound, err.Error())
		return
	}

	reuse.Success(w, "Backup job status", job)
}

// DownloadProductBackup streams the completed backup file (CSV, XLSX, or PDF) to the merchant.
func (c *ProductController) DownloadProductBackup(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	jobID := chi.URLParam(r, "jobId")
	data, filename, contentType, err := c.productService.GetProductBackupFile(claims.UserID, jobID)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func getMapFloat(m map[string]interface{}, keys ...string) float64 {
	for _, k := range keys {
		if val, exists := m[k]; exists && val != nil {
			switch v := val.(type) {
			case float64:
				return v
			case json.Number:
				if f, err := v.Float64(); err == nil {
					return f
				}
			case string:
				cleaned := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(v, "₹", ""), ",", ""))
				cleaned = strings.TrimPrefix(cleaned, "Rs.")
				cleaned = strings.TrimPrefix(cleaned, "Rs")
				if f, err := strconv.ParseFloat(cleaned, 64); err == nil {
					return f
				}
			}
		}
	}
	return 0
}

func getMapInt(m map[string]interface{}, keys ...string) int {
	for _, k := range keys {
		if val, exists := m[k]; exists && val != nil {
			switch v := val.(type) {
			case int:
				return v
			case float64:
				return int(v)
			case json.Number:
				if i, err := v.Int64(); err == nil {
					return int(i)
				}
			case string:
				cleaned := strings.TrimSpace(strings.ReplaceAll(v, ",", ""))
				if i, err := strconv.Atoi(cleaned); err == nil {
					return i
				}
				if f, err := strconv.ParseFloat(cleaned, 64); err == nil {
					return int(f)
				}
			}
		}
	}
	return 0
}

// DownloadImportTemplate serves a ready-to-use sample CSV or Excel import template file (Protected / Public)
func (c *ProductController) DownloadImportTemplate(w http.ResponseWriter, r *http.Request) {
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "xlsx" || format == "excel" || strings.HasSuffix(strings.ToLower(r.URL.Path), ".xlsx") {
		excelBytes, err := c.productService.GenerateExcelImportTemplate()
		if err != nil {
			reuse.Error(w, http.StatusInternalServerError, "failed to generate Excel template: "+err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="shopsilo_products_import_template.xlsx"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(excelBytes)
		return
	}

	csvBytes := c.productService.GenerateCSVImportTemplate()
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="shopsilo_products_import_template.csv"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(csvBytes)
}
