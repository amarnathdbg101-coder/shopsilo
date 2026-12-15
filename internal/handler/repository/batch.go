// Package repository handles database queries for inventory batch expiry and auto-markdowns.
package repository

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/model"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

var (
	ErrBatchNotFound = errors.New("product batch not found")
)

// BatchRepo manages database queries for product batches and expiry radars.
type BatchRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

// NewBatchRepo initializes BatchRepo.
func NewBatchRepo(db *pgxpool.Pool, logger *zap.Logger) *BatchRepo {
	return &BatchRepo{
		db:     db,
		logger: logger,
	}
}

// Create inserts a new inventory batch lot.
func (r *BatchRepo) Create(ctx context.Context, b *model.ProductBatch) (*model.ProductBatch, error) {
	if b.CurrentSellingPrice <= 0 {
		b.CurrentSellingPrice = b.OriginalSellingPrice
	}
	if b.Status == "" {
		b.Status = model.BatchStatusActive
	}

	query := `
		INSERT INTO product_batches (
			shop_id, product_id, variant_id, batch_number, mfg_date, expiry_date,
			quantity, cost_price, original_selling_price, current_selling_price,
			markdown_percent, is_markdown_applied, status, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW(), NOW())
		RETURNING id, created_at, updated_at;
	`
	err := r.db.QueryRow(ctx, query,
		b.ShopID, b.ProductID, b.VariantID, b.BatchNumber, b.MfgDate, b.ExpiryDate,
		b.Quantity, b.CostPrice, b.OriginalSellingPrice, b.CurrentSellingPrice,
		b.MarkdownPercent, b.IsMarkdownApplied, b.Status,
	).Scan(&b.ID, &b.CreatedAt, &b.UpdatedAt)

	if err != nil {
		r.logger.Error("failed to insert product batch", zap.Error(err), zap.String("shop_id", b.ShopID))
		return nil, err
	}
	return b, nil
}

// GetByID finds a batch by its UUID.
func (r *BatchRepo) GetByID(ctx context.Context, batchID string) (*model.ProductBatch, error) {
	query := `
		SELECT b.id, b.shop_id, b.product_id, COALESCE(p.name, ''), b.variant_id, b.batch_number,
		       b.mfg_date, b.expiry_date, b.quantity, b.cost_price, b.original_selling_price,
		       b.current_selling_price, b.markdown_percent, b.is_markdown_applied, b.status,
		       b.created_at, b.updated_at
		FROM product_batches b
		JOIN products p ON p.id = b.product_id
		WHERE b.id = $1;
	`
	b := &model.ProductBatch{}
	err := r.db.QueryRow(ctx, query, batchID).Scan(
		&b.ID, &b.ShopID, &b.ProductID, &b.ProductName, &b.VariantID, &b.BatchNumber,
		&b.MfgDate, &b.ExpiryDate, &b.Quantity, &b.CostPrice, &b.OriginalSellingPrice,
		&b.CurrentSellingPrice, &b.MarkdownPercent, &b.IsMarkdownApplied, &b.Status,
		&b.CreatedAt, &b.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBatchNotFound
		}
		return nil, err
	}
	today := time.Now().Truncate(24 * time.Hour)
	b.DaysToExpiry = int(b.ExpiryDate.Truncate(24*time.Hour).Sub(today).Hours() / 24)
	return b, nil
}

// ListNearExpiry finds all active batches expiring within the given days window (e.g. 30 days).
func (r *BatchRepo) ListNearExpiry(ctx context.Context, shopID string, daysWindow int) ([]*model.ProductBatch, error) {
	if daysWindow <= 0 {
		daysWindow = 30
	}

	query := `
		SELECT b.id, b.shop_id, b.product_id, COALESCE(p.name, ''), b.variant_id, b.batch_number,
		       b.mfg_date, b.expiry_date, b.quantity, b.cost_price, b.original_selling_price,
		       b.current_selling_price, b.markdown_percent, b.is_markdown_applied, b.status,
		       b.created_at, b.updated_at
		FROM product_batches b
		JOIN products p ON p.id = b.product_id
		WHERE b.shop_id = $1
		  AND b.quantity > 0
		  AND b.expiry_date <= CURRENT_DATE + ($2 || ' days')::interval
		ORDER BY b.expiry_date ASC;
	`
	rows, err := r.db.Query(ctx, query, shopID, daysWindow)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	today := time.Now().Truncate(24 * time.Hour)
	batches := make([]*model.ProductBatch, 0)
	for rows.Next() {
		b := &model.ProductBatch{}
		err := rows.Scan(
			&b.ID, &b.ShopID, &b.ProductID, &b.ProductName, &b.VariantID, &b.BatchNumber,
			&b.MfgDate, &b.ExpiryDate, &b.Quantity, &b.CostPrice, &b.OriginalSellingPrice,
			&b.CurrentSellingPrice, &b.MarkdownPercent, &b.IsMarkdownApplied, &b.Status,
			&b.CreatedAt, &b.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		b.DaysToExpiry = int(b.ExpiryDate.Truncate(24*time.Hour).Sub(today).Hours() / 24)
		batches = append(batches, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return batches, nil
}

// RunAutoMarkdownEngine scans batches, expires past-dated ones, and discounts near-expiry lots.
func (r *BatchRepo) RunAutoMarkdownEngine(ctx context.Context, shopID string, daysThreshold int, defaultMarkdownPercent float64) (scanned int, markdownsApplied int, expiredCount int, capitalProtected float64, updated []*model.ProductBatch, err error) {
	if daysThreshold <= 0 {
		daysThreshold = 30
	}
	if defaultMarkdownPercent <= 0 {
		defaultMarkdownPercent = 20.00
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, 0, 0, 0, nil, err
	}
	defer tx.Rollback(ctx)

	// Fetch all candidate batches
	query := `
		SELECT b.id, b.shop_id, b.product_id, COALESCE(p.name, ''), b.variant_id, b.batch_number,
		       b.mfg_date, b.expiry_date, b.quantity, b.cost_price, b.original_selling_price,
		       b.current_selling_price, b.markdown_percent, b.is_markdown_applied, b.status
		FROM product_batches b
		JOIN products p ON p.id = b.product_id
		WHERE b.shop_id = $1 AND b.quantity > 0 AND b.status != 'SOLD_OUT'
		FOR UPDATE OF b;
	`
	rows, err := tx.Query(ctx, query, shopID)
	if err != nil {
		return 0, 0, 0, 0, nil, err
	}
	defer rows.Close()

	now := time.Now().Truncate(24 * time.Hour)
	thresholdDate := now.Add(time.Duration(daysThreshold) * 24 * time.Hour)

	var candidates []*model.ProductBatch
	for rows.Next() {
		b := &model.ProductBatch{}
		err := rows.Scan(
			&b.ID, &b.ShopID, &b.ProductID, &b.ProductName, &b.VariantID, &b.BatchNumber,
			&b.MfgDate, &b.ExpiryDate, &b.Quantity, &b.CostPrice, &b.OriginalSellingPrice,
			&b.CurrentSellingPrice, &b.MarkdownPercent, &b.IsMarkdownApplied, &b.Status,
		)
		if err != nil {
			return 0, 0, 0, 0, nil, err
		}
		candidates = append(candidates, b)
	}
	if err := rows.Err(); err != nil {
		return 0, 0, 0, 0, nil, err
	}
	rows.Close()

	scanned = len(candidates)
	updated = make([]*model.ProductBatch, 0, len(candidates))
	batch := &pgx.Batch{}
	queued := 0

	for _, b := range candidates {
		exp := b.ExpiryDate.Truncate(24 * time.Hour)

		// 1. Expired Lot
		if exp.Before(now) {
			expiredCount++
			b.Status = model.BatchStatusExpired
			batch.Queue(`UPDATE product_batches SET status = 'EXPIRED', updated_at = NOW() WHERE id = $1`, b.ID)
			queued++
			updated = append(updated, b)
			continue
		}

		// 2. Near-Expiry Lot (within threshold e.g. <= 30 days)
		if !exp.After(thresholdDate) {
			discountPercent := b.MarkdownPercent
			if discountPercent <= 0 {
				discountPercent = defaultMarkdownPercent
			}

			// Apply markdown if not already applied
			if !b.IsMarkdownApplied {
				// Calculate discounted selling price (never below cost price)
				discMultiplier := (100.0 - discountPercent) / 100.0
				discountedPrice := math.Round(b.OriginalSellingPrice*discMultiplier*100) / 100
				if discountedPrice < b.CostPrice {
					discountedPrice = b.CostPrice // Preserve break-even capital
				}

				b.CurrentSellingPrice = discountedPrice
				b.MarkdownPercent = discountPercent
				b.IsMarkdownApplied = true
				b.Status = model.BatchStatusNearExpiry

				batch.Queue(`
					UPDATE product_batches
					SET current_selling_price = $1,
					    markdown_percent = $2,
					    is_markdown_applied = true,
					    status = 'NEAR_EXPIRY',
					    updated_at = NOW()
					WHERE id = $3
				`, discountedPrice, discountPercent, b.ID)
				queued++

				markdownsApplied++
				capitalProtected += float64(b.Quantity) * b.CostPrice
				updated = append(updated, b)
			}
		}
	}

	if queued > 0 {
		br := tx.SendBatch(ctx, batch)
		for i := 0; i < queued; i++ {
			if _, execErr := br.Exec(); execErr != nil {
				_ = br.Close()
				return 0, 0, 0, 0, nil, execErr
			}
		}
		if closeErr := br.Close(); closeErr != nil {
			return 0, 0, 0, 0, nil, closeErr
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, 0, 0, 0, nil, err
	}
	return scanned, markdownsApplied, expiredCount, capitalProtected, updated, nil
}

// GetExpirySummary computes shop-wide batch inventory risk metrics.
func (r *BatchRepo) GetExpirySummary(ctx context.Context, shopID string) (*dto.ExpiryRadarSummaryResponse, error) {
	query := `
		SELECT 
			COUNT(*),
			COALESCE(SUM(CASE WHEN expiry_date <= CURRENT_DATE + INTERVAL '30 days' THEN quantity * cost_price ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN expiry_date < CURRENT_DATE THEN quantity * cost_price ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN expiry_date >= CURRENT_DATE AND expiry_date <= CURRENT_DATE + INTERVAL '7 days' THEN quantity * cost_price ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN expiry_date > CURRENT_DATE + INTERVAL '7 days' AND expiry_date <= CURRENT_DATE + INTERVAL '30 days' THEN quantity * cost_price ELSE 0 END), 0),
			COUNT(CASE WHEN expiry_date < CURRENT_DATE THEN 1 END),
			COUNT(CASE WHEN expiry_date >= CURRENT_DATE AND expiry_date <= CURRENT_DATE + INTERVAL '7 days' THEN 1 END),
			COUNT(CASE WHEN expiry_date > CURRENT_DATE + INTERVAL '7 days' AND expiry_date <= CURRENT_DATE + INTERVAL '30 days' THEN 1 END),
			COUNT(CASE WHEN expiry_date > CURRENT_DATE + INTERVAL '30 days' THEN 1 END)
		FROM product_batches
		WHERE shop_id = $1 AND quantity > 0;
	`
	res := &dto.ExpiryRadarSummaryResponse{}
	err := r.db.QueryRow(ctx, query, shopID).Scan(
		&res.TotalLotsTracked,
		&res.CapitalAtRisk30D,
		&res.ExpiredCapitalLost,
		&res.CriticalCapitalAtRisk,
		&res.WarningCapitalAtRisk,
		&res.ExpiredCount,
		&res.CriticalCount,
		&res.WarningCount,
		&res.UpcomingCount,
	)
	if err != nil {
		r.logger.Error("failed to query expiry summary", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}
	return res, nil
}

// ApplyBatchMarkdown sets a targeted clearance markdown for a single batch.
func (r *BatchRepo) ApplyBatchMarkdown(ctx context.Context, shopID string, batchID string, markdownPercent float64, customPrice *float64) (*model.ProductBatch, error) {
	b, err := r.GetByID(ctx, batchID)
	if err != nil {
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, errors.New("unauthorized access to batch")
	}

	sellingPrice := b.OriginalSellingPrice
	if customPrice != nil && *customPrice > 0 {
		sellingPrice = *customPrice
	} else if markdownPercent > 0 {
		discMultiplier := (100.0 - markdownPercent) / 100.0
		sellingPrice = math.Round(b.OriginalSellingPrice*discMultiplier*100) / 100
	}

	query := `
		UPDATE product_batches
		SET current_selling_price = $1,
		    markdown_percent = $2,
		    is_markdown_applied = true,
		    status = 'NEAR_EXPIRY',
		    updated_at = NOW()
		WHERE id = $3 AND shop_id = $4
		RETURNING updated_at;
	`
	err = r.db.QueryRow(ctx, query, sellingPrice, markdownPercent, batchID, shopID).Scan(&b.UpdatedAt)
	if err != nil {
		return nil, err
	}
	b.CurrentSellingPrice = sellingPrice
	b.MarkdownPercent = markdownPercent
	b.IsMarkdownApplied = true
	b.Status = model.BatchStatusNearExpiry
	today := time.Now().Truncate(24 * time.Hour)
	b.DaysToExpiry = int(b.ExpiryDate.Truncate(24*time.Hour).Sub(today).Hours() / 24)
	return b, nil
}

// WriteOff removes stock from an expired batch and updates store inventory atomically with FOR UPDATE locking.
func (r *BatchRepo) WriteOff(ctx context.Context, shopID string, batchID string, qty int, reason string) (*model.ProductBatch, error) {
	if qty <= 0 {
		return nil, errors.New("write-off quantity must be greater than zero")
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	b := &model.ProductBatch{}
	err = tx.QueryRow(ctx, `
		SELECT id, shop_id, product_id, variant_id, batch_number, mfg_date, expiry_date,
		       quantity, cost_price, original_selling_price, current_selling_price,
		       markdown_percent, is_markdown_applied, status
		FROM product_batches
		WHERE id = $1
		FOR UPDATE;
	`, batchID).Scan(
		&b.ID, &b.ShopID, &b.ProductID, &b.VariantID, &b.BatchNumber, &b.MfgDate, &b.ExpiryDate,
		&b.Quantity, &b.CostPrice, &b.OriginalSellingPrice, &b.CurrentSellingPrice,
		&b.MarkdownPercent, &b.IsMarkdownApplied, &b.Status,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBatchNotFound
		}
		return nil, err
	}
	if b.ShopID != shopID {
		return nil, errors.New("unauthorized access to batch")
	}
	if b.Quantity <= 0 {
		return nil, errors.New("batch already has zero remaining quantity")
	}
	if qty > b.Quantity {
		qty = b.Quantity
	}

	newQty := b.Quantity - qty
	newStatus := b.Status
	if newQty <= 0 {
		newQty = 0
		newStatus = model.BatchStatusExpired
	}

	_, err = tx.Exec(ctx, `
		UPDATE product_batches
		SET quantity = $1,
		    status = $2,
		    updated_at = NOW()
		WHERE id = $3 AND shop_id = $4;
	`, newQty, newStatus, batchID, shopID)
	if err != nil {
		return nil, err
	}

	// Update inventory available quantity for the parent product (never dropping below reserved_quantity)
	_, err = tx.Exec(ctx, `
		UPDATE inventory
		SET quantity = GREATEST(reserved_quantity, quantity - $1),
		    updated_at = NOW()
		WHERE product_id = $2;
	`, qty, b.ProductID)
	if err != nil {
		return nil, fmt.Errorf("failed to adjust inventory during batch write-off: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	b.Quantity = newQty
	b.Status = newStatus
	today := time.Now().Truncate(24 * time.Hour)
	b.DaysToExpiry = int(b.ExpiryDate.Truncate(24*time.Hour).Sub(today).Hours() / 24)
	return b, nil
}
