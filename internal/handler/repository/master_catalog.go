package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"shopMe/internal/handler/model"
	"shopMe/internal/utils"
)

// MasterCatalogRepo handles database operations for the universal master product catalog.
type MasterCatalogRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
	cache  *CatalogMemoryCache
}

func NewMasterCatalogRepo(db *pgxpool.Pool, logger *zap.Logger) *MasterCatalogRepo {
	cache := NewCatalogMemoryCache(10000, logger)
	repo := &MasterCatalogRepo{
		db:     db,
		logger: logger,
		cache:  cache,
	}

	// Asynchronously warm up the top products in cache from DB
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = cache.WarmUp(ctx, db, 2000)
	}()

	return repo
}

// Cache returns the in-memory catalog cache for direct inspection or testing.
func (r *MasterCatalogRepo) Cache() *CatalogMemoryCache {
	return r.cache
}

// FindByBarcode performs an instant O(log n) indexed lookup on master_catalog_products with in-memory caching.
func (r *MasterCatalogRepo) FindByBarcode(ctx context.Context, barcode string) (*model.MasterCatalogProduct, error) {
	cleanBarcode := utils.CleanBarcode(barcode)
	if cleanBarcode == "" {
		return nil, errors.New("barcode cannot be empty")
	}

	// 1. Ultra-fast In-Memory Hot Cache Check (0.05ms)
	if item, found := r.cache.Get(cleanBarcode); found && item != nil {
		return item, nil
	}

	variants := utils.GenerateBarcodeVariants(cleanBarcode)
	if len(variants) == 0 {
		variants = []string{strings.ToLower(cleanBarcode)}
	}
	lowerVariants := make([]string, 0, len(variants))
	for _, v := range variants {
		lowerVariants = append(lowerVariants, strings.ToLower(strings.TrimSpace(v)))
	}

	query := `
		SELECT 
			id, barcode, name, brand, category, unit, mrp, selling_price,
			COALESCE(description, ''), COALESCE(image_url, ''),
			COALESCE(images, '[]'::jsonb), COALESCE(attributes, '{}'::jsonb),
			COALESCE(weight, 0), COALESCE(base_unit, ''), COALESCE(pack_unit, ''), COALESCE(pack_size, 1),
			COALESCE(is_tax_inclusive, true), COALESCE(track_expiry, false),
			COALESCE(hsn_code, ''), gst_rate, source, trust_score, is_verified,
			COALESCE(is_barcode_approved, true), COALESCE(approval_status, 'approved'),
			scan_count, created_at, updated_at
		FROM master_catalog_products
		WHERE (
			TRIM(LOWER(barcode)) = ANY($1)
			OR TRIM(LOWER(REPLACE(REPLACE(barcode, '-', ''), '_', ''))) = ANY($1)
		) AND deleted_at IS NULL
		  AND COALESCE(is_barcode_approved, true) = true
		  AND COALESCE(approval_status, 'approved') = 'approved'
		ORDER BY scan_count DESC, is_verified DESC
		LIMIT 1;
	`

	var p model.MasterCatalogProduct
	var rawImages, rawAttrs []byte
	err := r.db.QueryRow(ctx, query, lowerVariants).Scan(
		&p.ID, &p.Barcode, &p.Name, &p.Brand, &p.Category, &p.Unit, &p.MRP, &p.SellingPrice,
		&p.Description, &p.ImageURL, &rawImages, &rawAttrs,
		&p.Weight, &p.BaseUnit, &p.PackUnit, &p.PackSize,
		&p.IsTaxInclusive, &p.TrackExpiry,
		&p.HSNCode, &p.GSTRate, &p.Source, &p.TrustScore,
		&p.IsVerified, &p.IsBarcodeApproved, &p.ApprovalStatus,
		&p.ScanCount, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil // Not found
		}
		r.logger.Error("master catalog barcode lookup query failed", zap.Error(err), zap.String("barcode", cleanBarcode))
		return nil, err
	}
	if len(rawImages) > 0 {
		_ = json.Unmarshal(rawImages, &p.Images)
	}
	if len(rawAttrs) > 0 {
		_ = json.Unmarshal(rawAttrs, &p.Attributes)
	}

	// Store in in-memory hot cache for instant future hits
	r.cache.Set(cleanBarcode, &p)
	r.cache.Set(p.Barcode, &p)

	// Increment scan popularity count asynchronously
	go func(id string) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = r.db.Exec(bgCtx, `UPDATE master_catalog_products SET scan_count = scan_count + 1 WHERE id = $1`, id)
	}(p.ID)

	return &p, nil
}

// FindShopProductByBarcode looks up whether the shop owner already has this product in active inventory.
func (r *MasterCatalogRepo) FindShopProductByBarcode(ctx context.Context, shopID, barcode string) (*model.Product, error) {
	cleanBarcode := utils.CleanBarcode(barcode)
	if cleanBarcode == "" || shopID == "" {
		return nil, nil
	}

	variants := utils.GenerateBarcodeVariants(cleanBarcode)
	if len(variants) == 0 {
		variants = []string{strings.ToLower(cleanBarcode)}
	}
	lowerVariants := make([]string, 0, len(variants))
	for _, v := range variants {
		lowerVariants = append(lowerVariants, strings.ToLower(strings.TrimSpace(v)))
	}

	query := `
		SELECT 
			p.id, p.shop_id, p.name, p.slug, p.description, COALESCE(p.sku, ''),
			p.price, COALESCE(p.cost_price, 0.0), COALESCE(p.compare_price, 0.0),
			COALESCE(p.weight, 0.0), p.images,
			p.tags, p.attributes, p.is_active, p.is_featured,
			FLOOR(COALESCE(i.quantity, 0))::int, FLOOR(COALESCE(i.low_stock_threshold, 5))::int,
			p.created_at, p.updated_at
		FROM products p
		LEFT JOIN inventory i ON i.product_id = p.id
		WHERE p.shop_id = $1 
		  AND (
		      TRIM(LOWER(COALESCE(p.sku, ''))) = ANY($2)
		      OR TRIM(LOWER(COALESCE(p.attributes->>'barcode', ''))) = ANY($2)
		      OR TRIM(LOWER(REPLACE(REPLACE(COALESCE(p.sku, ''), '-', ''), '_', ''))) = ANY($2)
		      OR TRIM(LOWER(REPLACE(REPLACE(COALESCE(p.attributes->>'barcode', ''), '-', ''), '_', ''))) = ANY($2)
		  )
		  AND p.is_active = true
		  AND p.deleted_at IS NULL
		LIMIT 1;
	`

	var p model.Product
	var rawImages []byte
	var rawAttrs []byte
	var invQuantity, invLowStock int

	err := r.db.QueryRow(ctx, query, shopID, lowerVariants).Scan(
		&p.ID, &p.ShopID, &p.Name, &p.Slug, &p.Description, &p.SKU,
		&p.Price, &p.CostPrice, &p.ComparePrice, &p.Weight,
		&rawImages, &p.Tags, &rawAttrs, &p.IsActive, &p.IsFeatured,
		&invQuantity, &invLowStock, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	if len(rawImages) > 0 {
		_ = json.Unmarshal(rawImages, &p.Images)
	}
	if len(rawAttrs) > 0 {
		_ = json.Unmarshal(rawAttrs, &p.Attributes)
	}

	p.StockQuantity = invQuantity
	p.LowStockThreshold = invLowStock
	p.UnitProfit = p.Price - p.CostPrice
	if p.Price > 0 {
		p.ProfitMarginPct = (p.UnitProfit / p.Price) * 100
	}

	return &p, nil
}

// FindAnyShopProductByBarcode searches across ALL shops in the products table
// if a product was added by any merchant with this barcode/SKU.
func (r *MasterCatalogRepo) FindAnyShopProductByBarcode(ctx context.Context, barcode string) (*model.MasterCatalogProduct, error) {
	clean := utils.CleanBarcode(barcode)
	if clean == "" {
		return nil, nil
	}

	variants := utils.GenerateBarcodeVariants(clean)
	if len(variants) == 0 {
		variants = []string{strings.ToLower(clean)}
	}
	lowerVariants := make([]string, 0, len(variants))
	for _, v := range variants {
		lowerVariants = append(lowerVariants, strings.ToLower(strings.TrimSpace(v)))
	}

	query := `
		SELECT 
			p.id,
			p.name,
			COALESCE(NULLIF(TRIM(p.attributes->>'brand'), ''), 'General'),
			COALESCE(NULLIF(TRIM(c.name), ''), 'General Store'),
			COALESCE(NULLIF(TRIM(p.attributes->>'unit'), ''), 'pcs'),
			COALESCE(p.compare_price, p.price, 0),
			COALESCE(p.price, 0),
			COALESCE(p.description, ''),
			COALESCE(p.images->>0, ''),
			COALESCE(p.attributes->>'hsn_code', ''),
			CASE 
				WHEN p.attributes->>'gst_rate' ~ '^[0-9]+(\.[0-9]+)?$' 
				THEN (p.attributes->>'gst_rate')::numeric 
				ELSE 5.0 
			END,
			p.created_at
		FROM products p
		LEFT JOIN categories c ON p.category_id = c.id
		WHERE (
			TRIM(LOWER(COALESCE(p.sku, ''))) = ANY($1)
			OR TRIM(LOWER(COALESCE(p.attributes->>'barcode', ''))) = ANY($1)
			OR TRIM(LOWER(REPLACE(REPLACE(COALESCE(p.sku, ''), '-', ''), '_', ''))) = ANY($1)
			OR TRIM(LOWER(REPLACE(REPLACE(COALESCE(p.attributes->>'barcode', ''), '-', ''), '_', ''))) = ANY($1)
		)
		AND p.is_active = true
		AND p.deleted_at IS NULL
		ORDER BY p.created_at DESC
		LIMIT 1;
	`

	var (
		id, name, brand, category, unit, desc, img, hsn string
		mrp, sp, gst                                    float64
		createdAt                                       time.Time
	)

	err := r.db.QueryRow(ctx, query, lowerVariants).Scan(
		&id, &name, &brand, &category, &unit, &mrp, &sp, &desc, &img, &hsn, &gst, &createdAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	mp := &model.MasterCatalogProduct{
		ID:           id,
		Barcode:      clean,
		Name:         name,
		Brand:        brand,
		Category:     category,
		Unit:         unit,
		MRP:          mrp,
		SellingPrice: sp,
		Description:  desc,
		ImageURL:     img,
		HSNCode:      hsn,
		GSTRate:      gst,
		Source:       "crowdsourced_shop",
		TrustScore:   85,
		IsVerified:   true,
		ScanCount:    1,
		CreatedAt:    createdAt,
		UpdatedAt:    time.Now(),
	}

	// Cache in RAM for instant repeat lookups
	r.cache.Set(clean, mp)

	// Auto-promote to master_catalog_products asynchronously so future lookups are O(1) indexed
	go func(item *model.MasterCatalogProduct) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = r.CreateMasterProduct(bgCtx, item)
	}(mp)

	return mp, nil
}

// BulkUpsert executes high-speed batch inserts using PostgreSQL COPY or unnested parameterized batching.
func (r *MasterCatalogRepo) BulkUpsert(ctx context.Context, items []model.MasterCatalogProduct) (inserted int, updated int, err error) {
	if len(items) == 0 {
		return 0, 0, nil
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx) // Safe: no-op if committed

	query := `
		INSERT INTO master_catalog_products (
			barcode, name, brand, category, unit, mrp, selling_price,
			description, image_url, hsn_code, gst_rate, source, trust_score, is_verified, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, NOW()
		)
		ON CONFLICT (TRIM(LOWER(barcode))) WHERE deleted_at IS NULL
		DO UPDATE SET
			name = EXCLUDED.name,
			brand = CASE WHEN EXCLUDED.brand <> '' THEN EXCLUDED.brand ELSE master_catalog_products.brand END,
			category = CASE WHEN EXCLUDED.category <> '' THEN EXCLUDED.category ELSE master_catalog_products.category END,
			unit = CASE WHEN EXCLUDED.unit <> '' THEN EXCLUDED.unit ELSE master_catalog_products.unit END,
			mrp = CASE WHEN EXCLUDED.mrp > 0 THEN EXCLUDED.mrp ELSE master_catalog_products.mrp END,
			selling_price = CASE WHEN EXCLUDED.selling_price > 0 THEN EXCLUDED.selling_price ELSE master_catalog_products.selling_price END,
			image_url = CASE WHEN EXCLUDED.image_url <> '' THEN EXCLUDED.image_url ELSE master_catalog_products.image_url END,
			hsn_code = CASE WHEN EXCLUDED.hsn_code <> '' THEN EXCLUDED.hsn_code ELSE master_catalog_products.hsn_code END,
			gst_rate = EXCLUDED.gst_rate,
			is_verified = EXCLUDED.is_verified,
			updated_at = NOW();
	`

	batch := &pgx.Batch{}
	for _, item := range items {
		cleanBarcode := strings.TrimSpace(item.Barcode)
		if cleanBarcode == "" || strings.TrimSpace(item.Name) == "" {
			continue
		}
		brand := strings.TrimSpace(item.Brand)
		cat := strings.TrimSpace(item.Category)
		if cat == "" {
			cat = "General Store"
		}
		unit := strings.TrimSpace(item.Unit)
		if unit == "" {
			unit = "piece"
		}

		batch.Queue(query,
			cleanBarcode, strings.TrimSpace(item.Name), brand, cat, unit,
			item.MRP, item.SellingPrice, strings.TrimSpace(item.Description),
			strings.TrimSpace(item.ImageURL), strings.TrimSpace(item.HSNCode),
			item.GSTRate, "admin_seed", 100, true,
		)
	}

	br := tx.SendBatch(ctx, batch)
	processed := 0
	for i := 0; i < batch.Len(); i++ {
		_, execErr := br.Exec()
		if execErr != nil {
			r.logger.Warn("batch item failed during master catalog seed", zap.Error(execErr), zap.Int("index", i))
		} else {
			processed++
		}
	}
	if closeErr := br.Close(); closeErr != nil {
		return 0, 0, fmt.Errorf("failed closing batch results: %w", closeErr)
	}

	if commitErr := tx.Commit(ctx); commitErr != nil {
		return 0, 0, fmt.Errorf("failed committing seed transaction: %w", commitErr)
	}

	return processed, 0, nil
}

// HardDeleteProduct permanently deletes a product and its inventory row (Admin Only).
func (r *MasterCatalogRepo) HardDeleteProduct(ctx context.Context, productID string) error {
	return utils.WithTx(ctx, r.db, func(tx pgx.Tx) error {
		// Delete from inventory first
		_, _ = tx.Exec(ctx, `DELETE FROM inventory WHERE product_id = $1`, productID)

		// Delete from products
		res, err := tx.Exec(ctx, `DELETE FROM products WHERE id = $1`, productID)
		if err != nil {
			return err
		}
		if res.RowsAffected() == 0 {
			return errors.New("product not found")
		}
		return nil
	})
}

// BatchHardDeleteProducts permanently deletes multiple products and their inventory rows (Admin Only).
func (r *MasterCatalogRepo) BatchHardDeleteProducts(ctx context.Context, productIDs []string) (int64, error) {
	if len(productIDs) == 0 {
		return 0, nil
	}
	var affected int64
	err := utils.WithTx(ctx, r.db, func(tx pgx.Tx) error {
		_, _ = tx.Exec(ctx, `DELETE FROM inventory WHERE product_id = ANY($1::uuid[])`, productIDs)
		res, err := tx.Exec(ctx, `DELETE FROM products WHERE id = ANY($1::uuid[])`, productIDs)
		if err != nil {
			return err
		}
		affected = res.RowsAffected()
		return nil
	})
	return affected, err
}

// HardDeleteAllSoftDeletedProducts permanently deletes all soft-deleted products and their inventory rows (Admin Only).
func (r *MasterCatalogRepo) HardDeleteAllSoftDeletedProducts(ctx context.Context) (int64, error) {
	var affected int64
	err := utils.WithTx(ctx, r.db, func(tx pgx.Tx) error {
		_, _ = tx.Exec(ctx, `DELETE FROM inventory WHERE product_id IN (SELECT id FROM products WHERE deleted_at IS NOT NULL)`)
		res, err := tx.Exec(ctx, `DELETE FROM products WHERE deleted_at IS NOT NULL`)
		if err != nil {
			return err
		}
		affected = res.RowsAffected()
		return nil
	})
	return affected, err
}
func (r *MasterCatalogRepo) ListMasterProducts(ctx context.Context, search, brand, category string, isVerified *bool, limit, offset int) ([]*model.MasterCatalogProduct, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	where := []string{"deleted_at IS NULL"}
	args := []interface{}{}
	argIdx := 1

	if s := strings.TrimSpace(search); s != "" {
		where = append(where, fmt.Sprintf("(name ILIKE $%d OR barcode ILIKE $%d OR brand ILIKE $%d OR COALESCE(hsn_code, '') ILIKE $%d)", argIdx, argIdx, argIdx, argIdx))
		args = append(args, "%"+s+"%")
		argIdx++
	}
	if b := strings.TrimSpace(brand); b != "" {
		where = append(where, fmt.Sprintf("brand ILIKE $%d", argIdx))
		args = append(args, b)
		argIdx++
	}
	if c := strings.TrimSpace(category); c != "" {
		where = append(where, fmt.Sprintf("category ILIKE $%d", argIdx))
		args = append(args, c)
		argIdx++
	}
	if isVerified != nil {
		where = append(where, fmt.Sprintf("is_verified = $%d", argIdx))
		args = append(args, *isVerified)
		argIdx++
	}

	whereClause := strings.Join(where, " AND ")

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM master_catalog_products WHERE %s", whereClause)
	var total int64
	if err := r.db.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	selectQuery := fmt.Sprintf(`
		SELECT 
			id, barcode, name, brand, category, unit, mrp, selling_price,
			COALESCE(description, ''), COALESCE(image_url, ''),
			COALESCE(hsn_code, ''), gst_rate, source, trust_score, is_verified,
			scan_count, created_at, updated_at
		FROM master_catalog_products
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d;
	`, whereClause, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := r.db.Query(ctx, selectQuery, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var products []*model.MasterCatalogProduct
	for rows.Next() {
		var p model.MasterCatalogProduct
		if err := rows.Scan(
			&p.ID, &p.Barcode, &p.Name, &p.Brand, &p.Category, &p.Unit, &p.MRP, &p.SellingPrice,
			&p.Description, &p.ImageURL, &p.HSNCode, &p.GSTRate, &p.Source, &p.TrustScore,
			&p.IsVerified, &p.ScanCount, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, 0, err
		}
		products = append(products, &p)
	}

	return products, total, nil
}

// CreateMasterProduct inserts a single master catalog product.
func (r *MasterCatalogRepo) CreateMasterProduct(ctx context.Context, p *model.MasterCatalogProduct) (*model.MasterCatalogProduct, error) {
	query := `
		INSERT INTO master_catalog_products (
			barcode, name, brand, category, unit, mrp, selling_price,
			description, image_url, hsn_code, gst_rate, source, trust_score, is_verified
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14
		)
		ON CONFLICT (barcode) DO UPDATE SET
			name = EXCLUDED.name,
			brand = EXCLUDED.brand,
			category = EXCLUDED.category,
			unit = EXCLUDED.unit,
			mrp = EXCLUDED.mrp,
			selling_price = EXCLUDED.selling_price,
			description = EXCLUDED.description,
			image_url = EXCLUDED.image_url,
			hsn_code = EXCLUDED.hsn_code,
			gst_rate = EXCLUDED.gst_rate,
			is_verified = EXCLUDED.is_verified,
			updated_at = NOW()
		RETURNING id, scan_count, created_at, updated_at;
	`
	if p.TrustScore <= 0 {
		p.TrustScore = 100
	}
	if p.Source == "" {
		p.Source = "admin_manual"
	}

	err := r.db.QueryRow(ctx, query,
		strings.TrimSpace(p.Barcode), strings.TrimSpace(p.Name), strings.TrimSpace(p.Brand),
		strings.TrimSpace(p.Category), strings.TrimSpace(p.Unit), p.MRP, p.SellingPrice,
		strings.TrimSpace(p.Description), strings.TrimSpace(p.ImageURL), strings.TrimSpace(p.HSNCode),
		p.GSTRate, p.Source, p.TrustScore, p.IsVerified,
	).Scan(&p.ID, &p.ScanCount, &p.CreatedAt, &p.UpdatedAt)

	if err != nil {
		return nil, err
	}
	r.cache.Set(p.Barcode, p)
	return p, nil
}

// UpdateMasterProduct updates an existing master catalog product by ID.
func (r *MasterCatalogRepo) UpdateMasterProduct(ctx context.Context, id string, p *model.MasterCatalogProduct) (*model.MasterCatalogProduct, error) {
	query := `
		UPDATE master_catalog_products SET
			barcode = $1, name = $2, brand = $3, category = $4, unit = $5,
			mrp = $6, selling_price = $7, description = $8, image_url = $9,
			hsn_code = $10, gst_rate = $11, is_verified = $12, trust_score = $13,
			updated_at = NOW()
		WHERE id = $14 AND deleted_at IS NULL
		RETURNING scan_count, created_at, updated_at;
	`
	err := r.db.QueryRow(ctx, query,
		strings.TrimSpace(p.Barcode), strings.TrimSpace(p.Name), strings.TrimSpace(p.Brand),
		strings.TrimSpace(p.Category), strings.TrimSpace(p.Unit), p.MRP, p.SellingPrice,
		strings.TrimSpace(p.Description), strings.TrimSpace(p.ImageURL), strings.TrimSpace(p.HSNCode),
		p.GSTRate, p.IsVerified, p.TrustScore, id,
	).Scan(&p.ScanCount, &p.CreatedAt, &p.UpdatedAt)

	if err != nil {
		return nil, err
	}
	p.ID = id
	r.cache.Set(p.Barcode, p)
	return p, nil
}

// DeleteMasterProduct soft-deletes a product from the master catalog.
func (r *MasterCatalogRepo) DeleteMasterProduct(ctx context.Context, id string) error {
	var barcode string
	err := r.db.QueryRow(ctx, `UPDATE master_catalog_products SET deleted_at = NOW() WHERE id = $1 AND deleted_at IS NULL RETURNING barcode`, id).Scan(&barcode)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("master catalog product not found")
		}
		return err
	}
	if barcode != "" {
		r.cache.Invalidate(barcode)
	}
	return nil
}

// BatchDeleteMasterProducts soft-deletes multiple master catalog products at once, freeing their barcodes.
func (r *MasterCatalogRepo) BatchDeleteMasterProducts(ctx context.Context, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	rows, err := r.db.Query(ctx, `UPDATE master_catalog_products SET deleted_at = NOW() WHERE id = ANY($1::uuid[]) AND deleted_at IS NULL RETURNING barcode`, ids)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var count int64
	for rows.Next() {
		var barcode string
		if err := rows.Scan(&barcode); err == nil && barcode != "" {
			r.cache.Invalidate(barcode)
		}
		count++
	}
	return count, rows.Err()
}

// DeleteAllMasterProducts soft-deletes all active master catalog products, freeing all barcodes for re-adding.
func (r *MasterCatalogRepo) DeleteAllMasterProducts(ctx context.Context) (int64, error) {
	rows, err := r.db.Query(ctx, `UPDATE master_catalog_products SET deleted_at = NOW() WHERE deleted_at IS NULL RETURNING barcode`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var count int64
	for rows.Next() {
		var barcode string
		if err := rows.Scan(&barcode); err == nil && barcode != "" {
			r.cache.Invalidate(barcode)
		}
		count++
	}
	return count, rows.Err()
}
func (r *MasterCatalogRepo) GetMasterCatalogStats(ctx context.Context) (map[string]interface{}, error) {
	query := `
		SELECT
			COUNT(*) AS total_products,
			COUNT(*) FILTER (WHERE is_verified = true) AS verified_products,
			COUNT(DISTINCT NULLIF(TRIM(brand), '')) AS total_brands,
			COUNT(DISTINCT NULLIF(TRIM(category), '')) AS total_categories,
			COALESCE(SUM(scan_count), 0) AS total_scans
		FROM master_catalog_products
		WHERE deleted_at IS NULL;
	`
	var totalProducts, verifiedProducts, totalBrands, totalCategories, totalScans int64
	err := r.db.QueryRow(ctx, query).Scan(&totalProducts, &verifiedProducts, &totalBrands, &totalCategories, &totalScans)
	if err != nil {
		return nil, err
	}

	var softDeletedTotal int64
	_ = r.db.QueryRow(ctx, `SELECT COUNT(*) FROM products WHERE deleted_at IS NOT NULL`).Scan(&softDeletedTotal)

	return map[string]interface{}{
		"total_products":        totalProducts,
		"verified_products":     verifiedProducts,
		"total_brands":          totalBrands,
		"total_categories":      totalCategories,
		"total_scans":           totalScans,
		"soft_deleted_products": softDeletedTotal,
	}, nil
}

// ListSoftDeletedProducts lists products that merchants soft-deleted, with shop name for audit/governance.
func (r *MasterCatalogRepo) ListSoftDeletedProducts(ctx context.Context, search string, limit, offset int) ([]map[string]interface{}, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	where := []string{"p.deleted_at IS NOT NULL"}
	args := []interface{}{}
	argIdx := 1

	if s := strings.TrimSpace(search); s != "" {
		where = append(where, fmt.Sprintf("(p.name ILIKE $%d OR s.name ILIKE $%d OR COALESCE(p.sku, '') ILIKE $%d)", argIdx, argIdx, argIdx))
		args = append(args, "%"+s+"%")
		argIdx++
	}

	whereClause := strings.Join(where, " AND ")

	countQuery := fmt.Sprintf(`
		SELECT COUNT(*)
		FROM products p
		JOIN shops s ON p.shop_id = s.id
		WHERE %s
	`, whereClause)

	var total int64
	if err := r.db.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	selectQuery := fmt.Sprintf(`
		SELECT 
			p.id, p.shop_id, s.name AS shop_name, p.name, COALESCE(p.sku, ''),
			p.price, COALESCE(p.cost_price, 0), FLOOR(COALESCE(i.quantity, 0))::int,
			p.deleted_at, p.created_at
		FROM products p
		JOIN shops s ON p.shop_id = s.id
		LEFT JOIN inventory i ON i.product_id = p.id
		WHERE %s
		ORDER BY p.deleted_at DESC
		LIMIT $%d OFFSET $%d;
	`, whereClause, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := r.db.Query(ctx, selectQuery, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var items []map[string]interface{}
	for rows.Next() {
		var (
			id, shopID, shopName, name, sku string
			price, costPrice                float64
			qty                             int
			deletedAt, createdAt            time.Time
		)
		if err := rows.Scan(&id, &shopID, &shopName, &name, &sku, &price, &costPrice, &qty, &deletedAt, &createdAt); err != nil {
			return nil, 0, err
		}
		items = append(items, map[string]interface{}{
			"id":         id,
			"shop_id":    shopID,
			"shop_name":  shopName,
			"name":       name,
			"sku":        sku,
			"price":      price,
			"cost_price": costPrice,
			"stock":      qty,
			"deleted_at": deletedAt,
			"created_at": createdAt,
		})
	}

	return items, total, nil
}

// RestoreProduct restores a soft-deleted shop product back to active status.
func (r *MasterCatalogRepo) RestoreProduct(ctx context.Context, productID string) error {
	res, err := r.db.Exec(ctx, `UPDATE products SET deleted_at = NULL, is_active = true WHERE id = $1 AND deleted_at IS NOT NULL`, productID)
	if err != nil {
		return err
	}
	if res.RowsAffected() == 0 {
		return errors.New("soft-deleted product not found")
	}
	return nil
}

// ListAllStoreProducts lists all non-deleted products across all shops for admin governance.
func (r *MasterCatalogRepo) ListAllStoreProducts(ctx context.Context, search, shopID, status string, limit, offset int) ([]map[string]interface{}, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	where := `WHERE p.deleted_at IS NULL`
	var args []interface{}
	idx := 1

	if strings.TrimSpace(shopID) != "" {
		where += fmt.Sprintf(` AND p.shop_id = $%d`, idx)
		args = append(args, strings.TrimSpace(shopID))
		idx++
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active":
		where += ` AND p.is_active = true`
	case "inactive":
		where += ` AND p.is_active = false`
	}
	if strings.TrimSpace(search) != "" {
		where += fmt.Sprintf(` AND (p.name ILIKE $%d OR COALESCE(p.sku, '') ILIKE $%d OR COALESCE(s.name, '') ILIKE $%d)`, idx, idx, idx)
		args = append(args, "%"+strings.TrimSpace(search)+"%")
		idx++
	}

	var total int64
	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM products p LEFT JOIN shops s ON s.id = p.shop_id %s`, where)
	if err := r.db.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	listQuery := fmt.Sprintf(`
		SELECT
			p.id,
			p.shop_id,
			COALESCE(s.name, 'Unknown Shop') AS shop_name,
			p.name,
			COALESCE(p.sku, ''),
			COALESCE(c.name, p.attributes->>'category_name', p.attributes->>'category', '') AS category_name,
			p.price,
			COALESCE(p.cost_price, 0),
			FLOOR(COALESCE(i.quantity, 0))::int,
			p.is_active,
			p.created_at
		FROM products p
		LEFT JOIN shops s ON s.id = p.shop_id
		LEFT JOIN categories c ON c.id = p.category_id
		LEFT JOIN inventory i ON i.product_id = p.id
		%s
		ORDER BY p.created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, idx, idx+1)
	args = append(args, limit, offset)

	rows, err := r.db.Query(ctx, listQuery, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]map[string]interface{}, 0)
	for rows.Next() {
		var (
			id, sID, shopName, name, sku, category string
			price, costPrice                       float64
			qty                                    int
			isActive                               bool
			createdAt                              time.Time
		)
		if err := rows.Scan(&id, &sID, &shopName, &name, &sku, &category, &price, &costPrice, &qty, &isActive, &createdAt); err != nil {
			return nil, 0, err
		}
		items = append(items, map[string]interface{}{
			"id":         id,
			"shop_id":    sID,
			"shop_name":  shopName,
			"name":       name,
			"sku":        sku,
			"category":   category,
			"price":      price,
			"cost_price": costPrice,
			"stock":      qty,
			"is_active":  isActive,
			"created_at": createdAt,
		})
	}
	return items, total, nil
}

// AdminUpdateStoreProduct updates core fields of any store product (Admin Only).
func (r *MasterCatalogRepo) AdminUpdateStoreProduct(ctx context.Context, productID, name, category string, price, costPrice float64, isActive bool) error {
	res, err := r.db.Exec(ctx, `
		UPDATE products
		SET name = $2,
		    attributes = CASE
		        WHEN $3 <> '' THEN jsonb_set(COALESCE(attributes, '{}'::jsonb), '{category_name}', to_jsonb($3::text))
		        ELSE attributes
		    END,
		    price = $4,
		    cost_price = $5,
		    is_active = $6,
		    updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, productID, name, category, price, costPrice, isActive)
	if err != nil {
		return err
	}
	if res.RowsAffected() == 0 {
		return errors.New("product not found")
	}
	return nil
}

// sanitizeCatalogAttributes strips merchant-private pricing/supplier keys before storing in global catalog.
func sanitizeCatalogAttributes(attrs map[string]interface{}) map[string]interface{} {
	if attrs == nil {
		return map[string]interface{}{}
	}
	cleaned := make(map[string]interface{}, len(attrs))
	blocked := map[string]bool{
		"price": true, "cost_price": true, "costprice": true, "floor_price": true,
		"floorprice": true, "compare_price": true, "mrp": true, "cogs": true,
		"wholesale_price": true, "purchase_price": true, "kharid_price": true,
		"supplier": true, "vendor": true, "dealer": true, "reorder_point": true,
		"sku": true, "internal_id": true,
	}
	for k, v := range attrs {
		if blocked[strings.ToLower(strings.TrimSpace(k))] {
			continue
		}
		cleaned[k] = v
	}
	return cleaned
}

// ListBarcodeSubmissions lists merchant-uploaded products that have a barcode for Admin approval/rejection.
func (r *MasterCatalogRepo) ListBarcodeSubmissions(ctx context.Context, status, search string, limit, offset int) ([]*model.BarcodeSubmissionItem, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	var conds []string
	var args []interface{}
	argIdx := 1

	conds = append(conds, "p.deleted_at IS NULL")
	conds = append(conds, "(TRIM(COALESCE(p.sku, '')) <> '' OR TRIM(COALESCE(p.attributes->>'barcode', '')) <> '')")

	cleanStatus := strings.ToLower(strings.TrimSpace(status))
	if cleanStatus == "" || cleanStatus == "pending" {
		conds = append(conds, "COALESCE(p.barcode_approval_status, 'none') IN ('none', 'pending')")
	} else if cleanStatus != "all" {
		conds = append(conds, fmt.Sprintf("COALESCE(p.barcode_approval_status, 'none') = $%d", argIdx))
		args = append(args, cleanStatus)
		argIdx++
	}

	if q := strings.TrimSpace(search); q != "" {
		conds = append(conds, fmt.Sprintf("(p.name ILIKE $%d OR COALESCE(p.sku, '') ILIKE $%d OR COALESCE(p.attributes->>'barcode', '') ILIKE $%d OR s.name ILIKE $%d)", argIdx, argIdx, argIdx, argIdx))
		args = append(args, "%"+q+"%")
		argIdx++
	}

	whereSQL := strings.Join(conds, " AND ")

	var total int64
	countQ := fmt.Sprintf(`SELECT COUNT(*) FROM products p JOIN shops s ON s.id = p.shop_id WHERE %s`, whereSQL)
	if err := r.db.QueryRow(ctx, countQ, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	listQ := fmt.Sprintf(`
		SELECT
			p.id, p.shop_id, COALESCE(s.name, ''),
			COALESCE(NULLIF(TRIM(p.attributes->>'barcode'), ''), TRIM(p.sku), '') AS barcode,
			p.name,
			COALESCE(p.attributes->>'brand', ''),
			COALESCE(c.name, p.attributes->>'category_name', 'General Store'),
			COALESCE(p.description, ''),
			COALESCE(NULLIF(p.base_unit, ''), NULLIF(p.attributes->>'unit', ''), 'piece'),
			COALESCE(p.base_unit, 'pcs'),
			COALESCE(p.pack_unit, ''),
			COALESCE(p.pack_size, 1)::float8,
			COALESCE(p.weight, 0)::float8,
			COALESCE(NULLIF(p.hsn_code, ''), p.attributes->>'hsn_code', ''),
			COALESCE(p.gst_rate, 0)::float8,
			COALESCE(p.is_tax_inclusive, true),
			COALESCE(p.track_expiry, false),
			COALESCE(p.images, '[]'::jsonb),
			COALESCE(p.attributes, '{}'::jsonb),
			COALESCE(p.barcode_approval_status, 'none'),
			p.created_at
		FROM products p
		JOIN shops s ON s.id = p.shop_id
		LEFT JOIN categories c ON c.id = p.category_id
		WHERE %s
		ORDER BY p.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, argIdx, argIdx+1)
	args = append(args, limit, offset)

	rows, err := r.db.Query(ctx, listQ, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var items []*model.BarcodeSubmissionItem
	for rows.Next() {
		var item model.BarcodeSubmissionItem
		var rawImages, rawAttrs []byte
		if err := rows.Scan(
			&item.ProductID, &item.ShopID, &item.ShopName, &item.Barcode,
			&item.Name, &item.Brand, &item.Category, &item.Description,
			&item.Unit, &item.BaseUnit, &item.PackUnit, &item.PackSize, &item.Weight,
			&item.HSNCode, &item.GSTRate, &item.IsTaxInclusive, &item.TrackExpiry,
			&rawImages, &rawAttrs, &item.BarcodeApprovalStatus, &item.CreatedAt,
		); err != nil {
			continue
		}
		if len(rawImages) > 0 {
			_ = json.Unmarshal(rawImages, &item.Images)
		}
		if len(rawAttrs) > 0 {
			var attrs map[string]interface{}
			if json.Unmarshal(rawAttrs, &attrs) == nil {
				item.Attributes = sanitizeCatalogAttributes(attrs)
			}
		}
		items = append(items, &item)
	}
	return items, total, nil
}

// ApproveProductForBarcode promotes a merchant product (with optional Admin edits) into master_catalog_products
// with prices strictly zeroed out and is_barcode_approved = true inside an ACID transaction.
func (r *MasterCatalogRepo) ApproveProductForBarcode(ctx context.Context, productID string, edit *model.ApproveBarcodeRequest) (*model.MasterCatalogProduct, error) {
	var approvedItem model.MasterCatalogProduct
	var approvedBarcode string

	err := utils.WithTx(ctx, r.db, func(tx pgx.Tx) error {
		var shopID, barcode, name, brand, cat, desc, unit, baseUnit, packUnit, hsn string
		var packSize, weight, gstRate float64
		var isTaxInc, trackExp bool
		var rawImages, rawAttrs []byte

		q := `
			SELECT
				p.shop_id,
				COALESCE(NULLIF(TRIM(p.attributes->>'barcode'), ''), TRIM(p.sku), ''),
				p.name,
				COALESCE(p.attributes->>'brand', ''),
				COALESCE(c.name, p.attributes->>'category_name', 'General Store'),
				COALESCE(p.description, ''),
				COALESCE(NULLIF(p.base_unit, ''), NULLIF(p.attributes->>'unit', ''), 'piece'),
				COALESCE(p.base_unit, 'pcs'),
				COALESCE(p.pack_unit, ''),
				COALESCE(p.pack_size, 1)::float8,
				COALESCE(p.weight, 0)::float8,
				COALESCE(NULLIF(p.hsn_code, ''), p.attributes->>'hsn_code', ''),
				COALESCE(p.gst_rate, 0)::float8,
				COALESCE(p.is_tax_inclusive, true),
				COALESCE(p.track_expiry, false),
				COALESCE(p.images, '[]'::jsonb),
				COALESCE(p.attributes, '{}'::jsonb)
			FROM products p
			LEFT JOIN categories c ON c.id = p.category_id
			WHERE p.id = $1 AND p.deleted_at IS NULL
			FOR UPDATE OF p;
		`
		if err := tx.QueryRow(ctx, q, productID).Scan(
			&shopID, &barcode, &name, &brand, &cat, &desc,
			&unit, &baseUnit, &packUnit, &packSize, &weight,
			&hsn, &gstRate, &isTaxInc, &trackExp, &rawImages, &rawAttrs,
		); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errors.New("product not found")
			}
			return err
		}

		cleanBarcode := utils.CleanBarcode(barcode)
		if cleanBarcode == "" {
			return errors.New("product does not have a valid barcode")
		}
		approvedBarcode = cleanBarcode

		var imgs []string
		if len(rawImages) > 0 {
			_ = json.Unmarshal(rawImages, &imgs)
		}
		var attrs map[string]interface{}
		if len(rawAttrs) > 0 {
			_ = json.Unmarshal(rawAttrs, &attrs)
		}

		// Apply optional Admin "Edit Before Approve" overrides
		if edit != nil {
			if strings.TrimSpace(edit.Name) != "" {
				name = strings.TrimSpace(edit.Name)
			}
			if edit.Brand != "" {
				brand = strings.TrimSpace(edit.Brand)
			}
			if strings.TrimSpace(edit.Category) != "" {
				cat = strings.TrimSpace(edit.Category)
			}
			if edit.Description != "" {
				desc = strings.TrimSpace(edit.Description)
			}
			if strings.TrimSpace(edit.Unit) != "" {
				unit = strings.TrimSpace(edit.Unit)
			}
			if strings.TrimSpace(edit.BaseUnit) != "" {
				baseUnit = strings.TrimSpace(edit.BaseUnit)
			}
			if edit.PackUnit != "" {
				packUnit = strings.TrimSpace(edit.PackUnit)
			}
			if edit.PackSize > 0 {
				packSize = edit.PackSize
			}
			if edit.Weight >= 0 {
				weight = edit.Weight
			}
			if edit.HSNCode != "" {
				hsn = strings.TrimSpace(edit.HSNCode)
			}
			if edit.GSTRate >= 0 {
				gstRate = edit.GSTRate
			}
			if edit.IsTaxInclusive != nil {
				isTaxInc = *edit.IsTaxInclusive
			}
			if edit.TrackExpiry != nil {
				trackExp = *edit.TrackExpiry
			}
			if edit.Images != nil {
				imgs = edit.Images
			}
			if edit.Attributes != nil {
				attrs = edit.Attributes
			}
		}

		attrs = sanitizeCatalogAttributes(attrs)
		if imgs == nil {
			imgs = []string{}
		}
		primaryImg := ""
		if len(imgs) > 0 {
			primaryImg = imgs[0]
		}
		imgsJSON, _ := json.Marshal(imgs)
		attrsJSON, _ := json.Marshal(attrs)

		// Normalize barcode lookup against idx_master_catalog_barcode (TRIM(LOWER(barcode))), including soft-deleted rows
		var existingMasterID string
		_ = tx.QueryRow(ctx, `SELECT id FROM master_catalog_products WHERE TRIM(LOWER(barcode)) = TRIM(LOWER($1)) LIMIT 1 FOR UPDATE`, cleanBarcode).Scan(&existingMasterID)

		// Guard against VARCHAR column length limits
		trunc := func(s string, max int) string {
			r := []rune(strings.TrimSpace(s))
			if len(r) > max {
				return string(r[:max])
			}
			return string(r)
		}
		cleanBarcode = trunc(cleanBarcode, 64)
		name = trunc(name, 255)
		brand = trunc(brand, 100)
		cat = trunc(cat, 100)
		unit = trunc(unit, 50)
		baseUnit = trunc(baseUnit, 32)
		packUnit = trunc(packUnit, 32)
		hsn = trunc(hsn, 32)

		if existingMasterID != "" {
			updateMasterQ := `
				UPDATE master_catalog_products SET
					barcode = $2, name = $3, brand = $4, category = $5, unit = $6,
					base_unit = $7, pack_unit = $8, pack_size = $9, weight = $10,
					mrp = 0, selling_price = 0, description = $11, image_url = $12,
					images = $13, attributes = $14, hsn_code = $15, gst_rate = $16,
					is_tax_inclusive = $17, track_expiry = $18,
					is_verified = true, is_barcode_approved = true, approval_status = 'approved',
					source_shop_id = $19, source_product_id = $20, deleted_at = NULL, updated_at = NOW()
				WHERE id = $1
				RETURNING id, created_at, updated_at;
			`
			if err := tx.QueryRow(ctx, updateMasterQ,
				existingMasterID, cleanBarcode, name, brand, cat, unit, baseUnit, packUnit, packSize, weight,
				desc, primaryImg, imgsJSON, attrsJSON, hsn, gstRate, isTaxInc, trackExp,
				shopID, productID,
			).Scan(&approvedItem.ID, &approvedItem.CreatedAt, &approvedItem.UpdatedAt); err != nil {
				return err
			}
		} else {
			upsertQ := `
				INSERT INTO master_catalog_products (
					barcode, name, brand, category, unit, base_unit, pack_unit, pack_size, weight,
					mrp, selling_price, description, image_url, images, attributes,
					hsn_code, gst_rate, is_tax_inclusive, track_expiry,
					source, trust_score, is_verified, is_barcode_approved, approval_status,
					source_shop_id, source_product_id, updated_at
				) VALUES (
					$1, $2, $3, $4, $5, $6, $7, $8, $9,
					0, 0, $10, $11, $12, $13,
					$14, $15, $16, $17,
					'merchant_approved', 100, true, true, 'approved',
					$18, $19, NOW()
				)
				ON CONFLICT (barcode) DO UPDATE SET
					name = EXCLUDED.name,
					brand = EXCLUDED.brand,
					category = EXCLUDED.category,
					unit = EXCLUDED.unit,
					base_unit = EXCLUDED.base_unit,
					pack_unit = EXCLUDED.pack_unit,
					pack_size = EXCLUDED.pack_size,
					weight = EXCLUDED.weight,
					mrp = 0,
					selling_price = 0,
					description = EXCLUDED.description,
					image_url = EXCLUDED.image_url,
					images = EXCLUDED.images,
					attributes = EXCLUDED.attributes,
					hsn_code = EXCLUDED.hsn_code,
					gst_rate = EXCLUDED.gst_rate,
					is_tax_inclusive = EXCLUDED.is_tax_inclusive,
					track_expiry = EXCLUDED.track_expiry,
					is_verified = true,
					is_barcode_approved = true,
					approval_status = 'approved',
					source_shop_id = EXCLUDED.source_shop_id,
					source_product_id = EXCLUDED.source_product_id,
					deleted_at = NULL,
					updated_at = NOW()
				RETURNING id, created_at, updated_at;
			`
			if err := tx.QueryRow(ctx, upsertQ,
				cleanBarcode, name, brand, cat, unit, baseUnit, packUnit, packSize, weight,
				desc, primaryImg, imgsJSON, attrsJSON,
				hsn, gstRate, isTaxInc, trackExp,
				shopID, productID,
			).Scan(&approvedItem.ID, &approvedItem.CreatedAt, &approvedItem.UpdatedAt); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `UPDATE products SET barcode_approval_status = 'approved', master_product_id = $2, updated_at = NOW() WHERE id = $1`, productID, approvedItem.ID); err != nil {
			return err
		}

		approvedItem.Barcode = cleanBarcode
		approvedItem.Name = name
		approvedItem.Brand = brand
		approvedItem.Category = cat
		approvedItem.Unit = unit
		approvedItem.BaseUnit = baseUnit
		approvedItem.PackUnit = packUnit
		approvedItem.PackSize = packSize
		approvedItem.Weight = weight
		approvedItem.MRP = 0
		approvedItem.SellingPrice = 0
		approvedItem.Description = desc
		approvedItem.ImageURL = primaryImg
		approvedItem.Images = imgs
		approvedItem.Attributes = attrs
		approvedItem.HSNCode = hsn
		approvedItem.GSTRate = gstRate
		approvedItem.IsTaxInclusive = isTaxInc
		approvedItem.TrackExpiry = trackExp
		approvedItem.Source = "merchant_approved"
		approvedItem.TrustScore = 100
		approvedItem.IsVerified = true
		approvedItem.IsBarcodeApproved = true
		approvedItem.ApprovalStatus = "approved"
		return nil
	})
	if err != nil {
		return nil, err
	}

	if approvedBarcode != "" {
		r.cache.Set(approvedBarcode, &approvedItem)
	}
	return &approvedItem, nil
}

// RejectProductForBarcode rejects a merchant product from being used for global barcode fast-add.
func (r *MasterCatalogRepo) RejectProductForBarcode(ctx context.Context, productID string) error {
	var barcode string
	err := utils.WithTx(ctx, r.db, func(tx pgx.Tx) error {
		q := `
			UPDATE products
			SET barcode_approval_status = 'rejected', updated_at = NOW()
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING COALESCE(NULLIF(TRIM(attributes->>'barcode'), ''), TRIM(sku), '');
		`
		if err := tx.QueryRow(ctx, q, productID).Scan(&barcode); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errors.New("product not found")
			}
			return err
		}
		_, _ = tx.Exec(ctx, `
			UPDATE master_catalog_products
			SET is_barcode_approved = false, approval_status = 'rejected', updated_at = NOW()
			WHERE source_product_id = $1
		`, productID)
		return nil
	})
	if err != nil {
		return err
	}
	if clean := utils.CleanBarcode(barcode); clean != "" {
		r.cache.Invalidate(clean)
	}
	return nil
}

// ToggleMasterBarcodeApproval enables or disables barcode fast-add for an existing master_catalog_products entry.
func (r *MasterCatalogRepo) ToggleMasterBarcodeApproval(ctx context.Context, masterID string, approved bool) error {
	status := "disabled"
	if approved {
		status = "approved"
	}
	var barcode string
	err := r.db.QueryRow(ctx, `
		UPDATE master_catalog_products
		SET is_barcode_approved = $2, approval_status = $3, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
		RETURNING barcode
	`, masterID, approved, status).Scan(&barcode)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("master catalog product not found")
		}
		return err
	}
	if clean := utils.CleanBarcode(barcode); clean != "" {
		r.cache.Invalidate(clean)
	}
	return nil
}

// AdminToggleStoreProductStatus activates or deactivates any store product (Admin Only).
func (r *MasterCatalogRepo) AdminToggleStoreProductStatus(ctx context.Context, productID string, isActive bool) error {
	res, err := r.db.Exec(ctx, `
		UPDATE products
		SET is_active = $2, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, productID, isActive)
	if err != nil {
		return err
	}
	if res.RowsAffected() == 0 {
		return errors.New("product not found")
	}
	return nil
}
