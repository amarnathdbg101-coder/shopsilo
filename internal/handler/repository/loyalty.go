// Package repository handle db query.
package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/model"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

type LoyaltyRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

func NewLoyaltyRepo(db *pgxpool.Pool, logger *zap.Logger) *LoyaltyRepo {
	return &LoyaltyRepo{
		db:     db,
		logger: logger,
	}
}

func (r *LoyaltyRepo) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return r.db.Begin(ctx)
}

// RecordReturnWithTx restocks product inventory, deducts earned points from customer, and logs return.
func (r *LoyaltyRepo) RecordReturnWithTx(ctx context.Context, tx pgx.Tx, ret *model.ProductReturn) error {
	query := `
		INSERT INTO product_returns (shop_id, user_id, product_id, reservation_id, quantity, refund_amount, reason, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		RETURNING id, created_at
	`
	err := tx.QueryRow(
		ctx,
		query,
		ret.ShopID,
		ret.UserID,
		ret.ProductID,
		ret.ReservationID,
		ret.Quantity,
		ret.RefundAmount,
		strings.TrimSpace(ret.Reason),
	).Scan(&ret.ID, &ret.CreatedAt)
	if err != nil {
		r.logger.Error("failed to insert product return", zap.Error(err))
		return err
	}

	// 1. Restock inventory
	invQuery := `
		UPDATE inventory
		SET quantity = quantity + $1, updated_at = NOW()
		WHERE product_id = $2
	`
	if _, err := tx.Exec(ctx, invQuery, ret.Quantity, ret.ProductID); err != nil {
		r.logger.Error("failed to restock returned item", zap.Error(err), zap.String("product_id", ret.ProductID))
		return err
	}

	// 2. Adjust loyalty points if customer ID is attached
	if ret.UserID != nil && *ret.UserID != "" && ret.RefundAmount > 0 {
		pointsToDeduct := int(ret.RefundAmount / 20)
		if pointsToDeduct > 0 {
			userQuery := `UPDATE users SET loyalty_points = GREATEST(0, loyalty_points - $1) WHERE id = $2`
			_, _ = tx.Exec(ctx, userQuery, pointsToDeduct, *ret.UserID)
		}
	}

	return nil
}

func (r *LoyaltyRepo) ListShopReturns(ctx context.Context, shopID string) ([]*model.ProductReturn, error) {
	query := `
		SELECT r.id, r.shop_id, COALESCE(r.user_id::text, ''), COALESCE(r.product_id::text, ''), COALESCE(r.reservation_id::text, ''), r.quantity, r.refund_amount,
		       COALESCE(r.reason, ''), r.created_at, p.name AS product_name
		FROM product_returns r
		JOIN products p ON r.product_id = p.id
		WHERE r.shop_id = $1
		ORDER BY r.created_at DESC
		LIMIT 50
	`
	rows, err := r.db.Query(ctx, query, shopID)
	if err != nil {
		r.logger.Error("failed to list shop returns", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}
	defer rows.Close()

	var list []*model.ProductReturn
	for rows.Next() {
		ret := &model.ProductReturn{}
		err := rows.Scan(
			&ret.ID,
			&ret.ShopID,
			&ret.UserID,
			&ret.ProductID,
			&ret.ReservationID,
			&ret.Quantity,
			&ret.RefundAmount,
			&ret.Reason,
			&ret.CreatedAt,
			&ret.ProductName,
		)
		if err != nil {
			r.logger.Error("failed to scan return row", zap.Error(err))
			return nil, err
		}
		list = append(list, ret)
	}

	return list, nil
}

func (r *LoyaltyRepo) CreateOffer(ctx context.Context, off *model.StoreOffer) (*model.StoreOffer, error) {
	if off.DiscountType == "" {
		off.DiscountType = "percentage"
	}
	if off.ApplicableDays == "" {
		off.ApplicableDays = "all"
	}
	if off.BannerTag == "" {
		off.BannerTag = "🔥 Special Offer"
	}

	query := `
		INSERT INTO store_offers (
			shop_id, title, description, discount_text, discount_type, discount_value,
			min_order_amount, max_discount, applicable_days, banner_tag, promo_code,
			min_points_required, is_active, expires_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, true, $13, NOW(), NOW())
		RETURNING id, shop_id, title, COALESCE(description, ''), discount_text,
			COALESCE(discount_type, 'percentage'), COALESCE(discount_value, 0),
			COALESCE(min_order_amount, 0), COALESCE(max_discount, 0),
			COALESCE(applicable_days, 'all'), COALESCE(banner_tag, '🔥 Special Offer'),
			COALESCE(promo_code, ''), min_points_required, is_active, expires_at, created_at, updated_at
	`
	created := &model.StoreOffer{}
	err := r.db.QueryRow(
		ctx,
		query,
		off.ShopID,
		strings.TrimSpace(off.Title),
		strings.TrimSpace(off.Description),
		strings.TrimSpace(off.DiscountText),
		off.DiscountType,
		off.DiscountValue,
		off.MinOrderAmount,
		off.MaxDiscount,
		off.ApplicableDays,
		off.BannerTag,
		off.PromoCode,
		off.MinPointsRequired,
		off.ExpiresAt,
	).Scan(
		&created.ID,
		&created.ShopID,
		&created.Title,
		&created.Description,
		&created.DiscountText,
		&created.DiscountType,
		&created.DiscountValue,
		&created.MinOrderAmount,
		&created.MaxDiscount,
		&created.ApplicableDays,
		&created.BannerTag,
		&created.PromoCode,
		&created.MinPointsRequired,
		&created.IsActive,
		&created.ExpiresAt,
		&created.CreatedAt,
		&created.UpdatedAt,
	)
	if err != nil {
		r.logger.Error("failed to create store offer", zap.Error(err), zap.String("shop_id", off.ShopID))
		return nil, err
	}

	return created, nil
}

func (r *LoyaltyRepo) ListOffers(ctx context.Context, shopID string, userPoints int) ([]*model.StoreOffer, error) {
	query := `
		SELECT id, shop_id, title, COALESCE(description, ''), discount_text,
		       COALESCE(discount_type, 'percentage'), COALESCE(discount_value, 0),
		       COALESCE(min_order_amount, 0), COALESCE(max_discount, 0),
		       COALESCE(applicable_days, 'all'), COALESCE(banner_tag, '🔥 Special Offer'),
		       COALESCE(promo_code, ''), min_points_required, is_active, expires_at, created_at, updated_at
		FROM store_offers
		WHERE shop_id = $1 AND is_active = true AND (expires_at IS NULL OR expires_at > NOW())
		ORDER BY min_points_required DESC, created_at DESC
	`
	rows, err := r.db.Query(ctx, query, shopID)
	if err != nil {
		r.logger.Error("failed to list offers", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}
	defer rows.Close()

	var offers []*model.StoreOffer
	for rows.Next() {
		off := &model.StoreOffer{}
		err := rows.Scan(
			&off.ID,
			&off.ShopID,
			&off.Title,
			&off.Description,
			&off.DiscountText,
			&off.DiscountType,
			&off.DiscountValue,
			&off.MinOrderAmount,
			&off.MaxDiscount,
			&off.ApplicableDays,
			&off.BannerTag,
			&off.PromoCode,
			&off.MinPointsRequired,
			&off.IsActive,
			&off.ExpiresAt,
			&off.CreatedAt,
			&off.UpdatedAt,
		)
		if err != nil {
			r.logger.Error("failed to scan offer row", zap.Error(err))
			return nil, err
		}
		off.IsUnlocked = userPoints >= off.MinPointsRequired
		offers = append(offers, off)
	}

	return offers, nil
}

// ListShopOffers lists all offers belonging to a shop (both active & paused) for the merchant dashboard
func (r *LoyaltyRepo) ListShopOffers(ctx context.Context, shopID string) ([]*model.StoreOffer, error) {
	query := `
		SELECT id, shop_id, title, COALESCE(description, ''), discount_text,
		       COALESCE(discount_type, 'percentage'), COALESCE(discount_value, 0),
		       COALESCE(min_order_amount, 0), COALESCE(max_discount, 0),
		       COALESCE(applicable_days, 'all'), COALESCE(banner_tag, '🔥 Special Offer'),
		       COALESCE(promo_code, ''), min_points_required, is_active, expires_at, created_at, updated_at
		FROM store_offers
		WHERE shop_id = $1
		ORDER BY is_active DESC, created_at DESC
	`
	rows, err := r.db.Query(ctx, query, shopID)
	if err != nil {
		r.logger.Error("failed to list shop offers for merchant", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}
	defer rows.Close()

	var offers []*model.StoreOffer
	for rows.Next() {
		off := &model.StoreOffer{}
		err := rows.Scan(
			&off.ID,
			&off.ShopID,
			&off.Title,
			&off.Description,
			&off.DiscountText,
			&off.DiscountType,
			&off.DiscountValue,
			&off.MinOrderAmount,
			&off.MaxDiscount,
			&off.ApplicableDays,
			&off.BannerTag,
			&off.PromoCode,
			&off.MinPointsRequired,
			&off.IsActive,
			&off.ExpiresAt,
			&off.CreatedAt,
			&off.UpdatedAt,
		)
		if err != nil {
			r.logger.Error("failed to scan merchant offer row", zap.Error(err))
			return nil, err
		}
		off.IsUnlocked = true
		offers = append(offers, off)
	}

	return offers, nil
}

// ListStorefrontOffers lists active offers for customer storefront, filtered by day of week if specified
func (r *LoyaltyRepo) ListStorefrontOffers(ctx context.Context, shopID string, day string) ([]*model.StoreOffer, error) {
	day = strings.ToLower(strings.TrimSpace(day))
	query := `
		SELECT id, shop_id, title, COALESCE(description, ''), discount_text,
		       COALESCE(discount_type, 'percentage'), COALESCE(discount_value, 0),
		       COALESCE(min_order_amount, 0), COALESCE(max_discount, 0),
		       COALESCE(applicable_days, 'all'), COALESCE(banner_tag, '🔥 Special Offer'),
		       COALESCE(promo_code, ''), min_points_required, is_active, expires_at, created_at, updated_at
		FROM store_offers
		WHERE shop_id = $1 AND is_active = true AND (expires_at IS NULL OR expires_at > NOW())
	`
	args := []interface{}{shopID}
	if day != "" && day != "all" {
		query += ` AND (applicable_days = 'all' OR applicable_days ILIKE '%' || $2 || '%')`
		args = append(args, day)
	}
	query += ` ORDER BY created_at DESC`

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		r.logger.Error("failed to list storefront offers", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}
	defer rows.Close()

	var offers []*model.StoreOffer
	for rows.Next() {
		off := &model.StoreOffer{}
		err := rows.Scan(
			&off.ID,
			&off.ShopID,
			&off.Title,
			&off.Description,
			&off.DiscountText,
			&off.DiscountType,
			&off.DiscountValue,
			&off.MinOrderAmount,
			&off.MaxDiscount,
			&off.ApplicableDays,
			&off.BannerTag,
			&off.PromoCode,
			&off.MinPointsRequired,
			&off.IsActive,
			&off.ExpiresAt,
			&off.CreatedAt,
			&off.UpdatedAt,
		)
		if err != nil {
			r.logger.Error("failed to scan storefront offer row", zap.Error(err))
			return nil, err
		}
		off.IsUnlocked = true
		offers = append(offers, off)
	}

	return offers, nil
}

func (r *LoyaltyRepo) ListAllActiveOffers(ctx context.Context, category string, limit int) ([]*model.StoreOffer, error) {
	if limit <= 0 || limit > 50 {
		limit = 30
	}

	query := `
		SELECT 
			so.id, so.shop_id, so.title, COALESCE(so.description, ''), so.discount_text,
			COALESCE(so.discount_type, 'percentage'), COALESCE(so.discount_value, 0),
			COALESCE(so.min_order_amount, 0), COALESCE(so.max_discount, 0),
			COALESCE(so.applicable_days, 'all'), COALESCE(so.banner_tag, '🔥 Special Offer'),
			COALESCE(so.promo_code, ''), so.min_points_required, so.is_active, so.expires_at, so.created_at, so.updated_at,
			s.name, s.slug, COALESCE(s.category, 'Store'), s.logo_url, s.latitude, s.longitude
		FROM store_offers so
		JOIN shops s ON s.id = so.shop_id
		WHERE so.is_active = true 
		  AND (so.expires_at IS NULL OR so.expires_at > NOW())
		  AND s.is_active = true
	`
	args := []interface{}{}
	if strings.TrimSpace(category) != "" {
		query += ` AND s.category ILIKE $1`
		args = append(args, "%"+strings.TrimSpace(category)+"%")
		query += fmt.Sprintf(` ORDER BY so.created_at DESC LIMIT %d`, limit)
	} else {
		query += fmt.Sprintf(` ORDER BY so.created_at DESC LIMIT %d`, limit)
	}

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		r.logger.Error("failed to list all active offers", zap.Error(err))
		return nil, err
	}
	defer rows.Close()

	var offers []*model.StoreOffer
	for rows.Next() {
		off := &model.StoreOffer{}
		err := rows.Scan(
			&off.ID,
			&off.ShopID,
			&off.Title,
			&off.Description,
			&off.DiscountText,
			&off.DiscountType,
			&off.DiscountValue,
			&off.MinOrderAmount,
			&off.MaxDiscount,
			&off.ApplicableDays,
			&off.BannerTag,
			&off.PromoCode,
			&off.MinPointsRequired,
			&off.IsActive,
			&off.ExpiresAt,
			&off.CreatedAt,
			&off.UpdatedAt,
			&off.ShopName,
			&off.ShopSlug,
			&off.ShopCategory,
			&off.ShopLogoURL,
			&off.ShopLatitude,
			&off.ShopLongitude,
		)
		if err != nil {
			r.logger.Error("failed to scan active offer row", zap.Error(err))
			return nil, err
		}
		off.IsUnlocked = true
		offers = append(offers, off)
	}

	return offers, nil
}

func (r *LoyaltyRepo) GetUserLoyalty(ctx context.Context, userID string) (*model.LoyaltySummary, error) {
	query := `SELECT COALESCE(name, 'Customer'), COALESCE(loyalty_points, 0) FROM users WHERE id = $1`
	var name string
	var points int
	err := r.db.QueryRow(ctx, query, userID).Scan(&name, &points)
	if err != nil {
		return nil, err
	}

	tier := "Bronze"
	nextPoints := 100 - points
	if points >= 300 {
		tier = "Gold VIP"
		nextPoints = 0
	} else if points >= 100 {
		tier = "Silver"
		nextPoints = 300 - points
	}

	return &model.LoyaltySummary{
		UserID:               userID,
		UserName:             name,
		Points:               points,
		Tier:                 tier,
		NextTierPointsNeeded: nextPoints,
	}, nil
}

func (r *LoyaltyRepo) AddLoyaltyPoints(ctx context.Context, tx pgx.Tx, userID string, points int) error {
	query := `UPDATE users SET loyalty_points = loyalty_points + $1 WHERE id = $2`
	_, err := tx.Exec(ctx, query, points, userID)
	return err
}

func (r *LoyaltyRepo) FindProductByBarcode(ctx context.Context, code string) (*model.Product, error) {
	query := `
		SELECT p.id, p.shop_id, p.name, p.slug, COALESCE(p.description, ''), p.sku, p.price, COALESCE(p.compare_price, 0),
		       p.category_id, p.images, COALESCE(p.weight, 0), p.is_active, p.is_featured, p.tags, p.created_at, p.updated_at,
		       FLOOR(COALESCE(i.quantity, 0))::int, FLOOR(COALESCE(i.reserved_quantity, 0))::int, FLOOR(COALESCE(i.low_stock_threshold, 10))::int
		FROM products p
		LEFT JOIN inventory i ON i.product_id = p.id
		WHERE (p.sku ILIKE $1 OR p.slug = LOWER(TRIM($1)) OR p.attributes->>'barcode' = TRIM($1) OR p.attributes->>'Barcode' = TRIM($1) OR p.attributes::text ILIKE '%' || TRIM($1) || '%' OR p.name ILIKE '%' || TRIM($1) || '%') AND p.is_active = true
		LIMIT 1
	`
	p := &model.Product{}
	var imagesBytes []byte
	inv := &model.Inventory{}

	err := r.db.QueryRow(ctx, query, strings.TrimSpace(code)).Scan(
		&p.ID,
		&p.ShopID,
		&p.Name,
		&p.Slug,
		&p.Description,
		&p.SKU,
		&p.Price,
		&p.ComparePrice,
		&p.CategoryID,
		&imagesBytes,
		&p.Weight,
		&p.IsActive,
		&p.IsFeatured,
		&p.Tags,
		&p.CreatedAt,
		&p.UpdatedAt,
		&inv.Quantity,
		&inv.ReservedQuantity,
		&inv.LowStockThreshold,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProductNotFound
		}
		r.logger.Error("failed to scan product by barcode", zap.Error(err), zap.String("code", code))
		return nil, err
	}

	p.Images = []string{}
	if len(imagesBytes) > 0 {
		_ = json.Unmarshal(imagesBytes, &p.Images)
	}

	inv.AvailableQuantity = inv.Quantity - inv.ReservedQuantity
	p.Inventory = inv

	return p, nil
}

func (r *LoyaltyRepo) GetOfferByID(ctx context.Context, offerID string) (*model.StoreOffer, error) {
	query := `
		SELECT id, shop_id, title, COALESCE(description, ''), discount_text,
		       COALESCE(discount_type, 'percentage'), COALESCE(discount_value, 0),
		       COALESCE(min_order_amount, 0), COALESCE(max_discount, 0),
		       COALESCE(applicable_days, 'all'), COALESCE(banner_tag, '🔥 Special Offer'),
		       COALESCE(promo_code, ''), min_points_required, is_active, expires_at, created_at, updated_at
		FROM store_offers
		WHERE id = $1
	`
	off := &model.StoreOffer{}
	err := r.db.QueryRow(ctx, query, offerID).Scan(
		&off.ID,
		&off.ShopID,
		&off.Title,
		&off.Description,
		&off.DiscountText,
		&off.DiscountType,
		&off.DiscountValue,
		&off.MinOrderAmount,
		&off.MaxDiscount,
		&off.ApplicableDays,
		&off.BannerTag,
		&off.PromoCode,
		&off.MinPointsRequired,
		&off.IsActive,
		&off.ExpiresAt,
		&off.CreatedAt,
		&off.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return off, nil
}

func (r *LoyaltyRepo) UpdateOffer(ctx context.Context, off *model.StoreOffer) (*model.StoreOffer, error) {
	if off.DiscountType == "" {
		off.DiscountType = "percentage"
	}
	if off.ApplicableDays == "" {
		off.ApplicableDays = "all"
	}
	if off.BannerTag == "" {
		off.BannerTag = "🔥 Special Offer"
	}

	query := `
		UPDATE store_offers
		SET title = $1, description = $2, discount_text = $3, discount_type = $4,
		    discount_value = $5, min_order_amount = $6, max_discount = $7,
		    applicable_days = $8, banner_tag = $9, promo_code = $10,
		    min_points_required = $11, is_active = $12, expires_at = $13, updated_at = NOW()
		WHERE id = $14 AND shop_id = $15
		RETURNING id, shop_id, title, COALESCE(description, ''), discount_text,
		          COALESCE(discount_type, 'percentage'), COALESCE(discount_value, 0),
		          COALESCE(min_order_amount, 0), COALESCE(max_discount, 0),
		          COALESCE(applicable_days, 'all'), COALESCE(banner_tag, '🔥 Special Offer'),
		          COALESCE(promo_code, ''), min_points_required, is_active, expires_at, created_at, updated_at
	`
	updated := &model.StoreOffer{}
	err := r.db.QueryRow(
		ctx,
		query,
		strings.TrimSpace(off.Title),
		strings.TrimSpace(off.Description),
		strings.TrimSpace(off.DiscountText),
		off.DiscountType,
		off.DiscountValue,
		off.MinOrderAmount,
		off.MaxDiscount,
		off.ApplicableDays,
		off.BannerTag,
		off.PromoCode,
		off.MinPointsRequired,
		off.IsActive,
		off.ExpiresAt,
		off.ID,
		off.ShopID,
	).Scan(
		&updated.ID,
		&updated.ShopID,
		&updated.Title,
		&updated.Description,
		&updated.DiscountText,
		&updated.DiscountType,
		&updated.DiscountValue,
		&updated.MinOrderAmount,
		&updated.MaxDiscount,
		&updated.ApplicableDays,
		&updated.BannerTag,
		&updated.PromoCode,
		&updated.MinPointsRequired,
		&updated.IsActive,
		&updated.ExpiresAt,
		&updated.CreatedAt,
		&updated.UpdatedAt,
	)
	if err != nil {
		r.logger.Error("failed to update offer", zap.Error(err), zap.String("offer_id", off.ID))
		return nil, err
	}
	return updated, nil
}

func (r *LoyaltyRepo) ToggleOffer(ctx context.Context, shopID string, offerID string) (*model.StoreOffer, error) {
	query := `
		UPDATE store_offers
		SET is_active = NOT is_active, updated_at = NOW()
		WHERE id = $1 AND shop_id = $2
		RETURNING id, shop_id, title, COALESCE(description, ''), discount_text,
		          COALESCE(discount_type, 'percentage'), COALESCE(discount_value, 0),
		          COALESCE(min_order_amount, 0), COALESCE(max_discount, 0),
		          COALESCE(applicable_days, 'all'), COALESCE(banner_tag, '🔥 Special Offer'),
		          COALESCE(promo_code, ''), min_points_required, is_active, expires_at, created_at, updated_at
	`
	updated := &model.StoreOffer{}
	err := r.db.QueryRow(ctx, query, offerID, shopID).Scan(
		&updated.ID,
		&updated.ShopID,
		&updated.Title,
		&updated.Description,
		&updated.DiscountText,
		&updated.DiscountType,
		&updated.DiscountValue,
		&updated.MinOrderAmount,
		&updated.MaxDiscount,
		&updated.ApplicableDays,
		&updated.BannerTag,
		&updated.PromoCode,
		&updated.MinPointsRequired,
		&updated.IsActive,
		&updated.ExpiresAt,
		&updated.CreatedAt,
		&updated.UpdatedAt,
	)
	if err != nil {
		r.logger.Error("failed to toggle offer status", zap.Error(err), zap.String("offer_id", offerID))
		return nil, err
	}
	return updated, nil
}

func (r *LoyaltyRepo) DeleteOffer(ctx context.Context, shopID string, offerID string) error {
	query := `DELETE FROM store_offers WHERE id = $1 AND shop_id = $2`
	_, err := r.db.Exec(ctx, query, offerID, shopID)
	return err
}

func (r *LoyaltyRepo) RecordOfferAudit(ctx context.Context, audit *dto.OfferAuditRecord) error {
	query := `
		INSERT INTO shop_offers_audit (
			offer_id, shop_id, action, previous_title, previous_discount_text, previous_description,
			new_title, new_discount_text, new_description, changed_by_user_id, created_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())
	`
	_, err := r.db.Exec(
		ctx,
		query,
		audit.OfferID,
		audit.ShopID,
		audit.Action,
		audit.PreviousTitle,
		audit.PreviousDiscountText,
		audit.PreviousDescription,
		audit.NewTitle,
		audit.NewDiscountText,
		audit.NewDescription,
		audit.ChangedByUserID,
	)
	if err != nil {
		r.logger.Error("failed to record offer audit track", zap.Error(err), zap.String("offer_id", audit.OfferID))
	}
	return err
}

func (r *LoyaltyRepo) GetOfferAuditHistory(ctx context.Context, shopID string) ([]*dto.OfferAuditRecord, error) {
	query := `
		SELECT id, offer_id, shop_id, action, COALESCE(previous_title, ''), COALESCE(previous_discount_text, ''), COALESCE(previous_description, ''),
		       COALESCE(new_title, ''), COALESCE(new_discount_text, ''), COALESCE(new_description, ''), COALESCE(changed_by_user_id::text, ''), created_at
		FROM shop_offers_audit
		WHERE shop_id = $1
		ORDER BY created_at DESC
		LIMIT 100
	`
	rows, err := r.db.Query(ctx, query, shopID)
	if err != nil {
		r.logger.Error("failed to query offer audit history", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}
	defer rows.Close()

	var records []*dto.OfferAuditRecord
	for rows.Next() {
		var rec dto.OfferAuditRecord
		var t time.Time
		err := rows.Scan(
			&rec.ID,
			&rec.OfferID,
			&rec.ShopID,
			&rec.Action,
			&rec.PreviousTitle,
			&rec.PreviousDiscountText,
			&rec.PreviousDescription,
			&rec.NewTitle,
			&rec.NewDiscountText,
			&rec.NewDescription,
			&rec.ChangedByUserID,
			&t,
		)
		if err != nil {
			r.logger.Error("failed to scan offer audit record", zap.Error(err))
			return nil, err
		}
		rec.CreatedAt = t.Format(time.RFC3339)
		records = append(records, &rec)
	}
	return records, nil
}
