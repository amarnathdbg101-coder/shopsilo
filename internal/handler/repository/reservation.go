// Package repository handle db query.
package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/model"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

var (
	ErrReservationNotFound  = errors.New("reservation not found")
	ErrReservationExpired   = errors.New("reservation has expired")
	ErrReservationNotActive = errors.New("reservation is not active")
	ErrInsufficientStock    = errors.New("insufficient stock to reserve product")
	ErrDuplicateUPIRef      = errors.New("this UTR / UPI reference number has already been submitted")
	ErrInvalidPaymentState  = errors.New("reservation is not eligible for this payment action")
)

type ReservationRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

func NewReservationRepo(db *pgxpool.Pool, logger *zap.Logger) *ReservationRepo {
	return &ReservationRepo{
		db:     db,
		logger: logger,
	}
}

func (r *ReservationRepo) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return r.db.Begin(ctx)
}

// ExpireStaleReservations updates all past-due active reservations and releases reserved inventory stock.
func (r *ReservationRepo) ExpireStaleReservations(ctx context.Context) error {
	query := `
		WITH expired_items AS (
			UPDATE reservations
			SET status = 'expired', updated_at = NOW()
			WHERE status = 'active' AND expires_at < NOW()
			RETURNING product_id, quantity
		),
		aggregated AS (
			SELECT product_id, SUM(quantity) AS total_qty
			FROM expired_items
			GROUP BY product_id
		)
		UPDATE inventory inv
		SET reserved_quantity = GREATEST(0, inv.reserved_quantity - agg.total_qty)
		FROM aggregated agg
		WHERE inv.product_id = agg.product_id;
	`
	_, err := r.db.Exec(ctx, query)
	if err != nil {
		r.logger.Error("failed to expire stale reservations", zap.Error(err))
		return err
	}
	return nil
}

func (r *ReservationRepo) CountActiveByUserID(ctx context.Context, userID string) (int, error) {
	query := `SELECT COUNT(*) FROM reservations WHERE user_id = $1 AND status = 'active' AND expires_at >= NOW()`
	var count int
	err := r.db.QueryRow(ctx, query, userID).Scan(&count)
	return count, err
}

func (r *ReservationRepo) CreateWithTx(ctx context.Context, tx pgx.Tx, res *model.Reservation) (*model.Reservation, error) {
	// Atomically reserve available stock only when sufficient unreserved quantity exists.
	invQuery := `
		UPDATE inventory
		SET reserved_quantity = reserved_quantity + $1,
		    updated_at = NOW()
		WHERE product_id = $2 AND (quantity - reserved_quantity) >= $1
	`
	cmdTag, err := tx.Exec(ctx, invQuery, res.Quantity, res.ProductID)
	if err != nil {
		r.logger.Error("failed to atomically update reserved inventory", zap.Error(err), zap.String("product_id", res.ProductID))
		return nil, err
	}
	if cmdTag.RowsAffected() == 0 {
		return nil, ErrInsufficientStock
	}

	paymentMethod := strings.TrimSpace(res.PaymentMethod)
	if paymentMethod == "" {
		paymentMethod = "PAY_AT_STORE"
	}
	paymentStatus := strings.TrimSpace(res.PaymentStatus)
	if paymentStatus == "" {
		paymentStatus = "UNPAID"
	}

	query := `
		INSERT INTO reservations (
			reservation_number, user_id, shop_id, product_id, quantity, pickup_code,
			status, expires_at, notes, payment_method, payment_status, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, 'active', $7, $8, $9, $10, NOW(), NOW())
		RETURNING id, reservation_number, user_id, shop_id, product_id, quantity, pickup_code,
		          status, expires_at, completed_at, COALESCE(notes, ''),
		          COALESCE(payment_method, 'PAY_AT_STORE'), COALESCE(payment_status, 'UNPAID'),
		          COALESCE(upi_ref_no, ''), payment_verified_at, COALESCE(payment_notes, ''),
		          created_at, updated_at
	`
	created := &model.Reservation{}
	err = tx.QueryRow(
		ctx,
		query,
		res.ReservationNumber,
		res.UserID,
		res.ShopID,
		res.ProductID,
		res.Quantity,
		res.PickupCode,
		res.ExpiresAt,
		strings.TrimSpace(res.Notes),
		paymentMethod,
		paymentStatus,
	).Scan(
		&created.ID,
		&created.ReservationNumber,
		&created.UserID,
		&created.ShopID,
		&created.ProductID,
		&created.Quantity,
		&created.PickupCode,
		&created.Status,
		&created.ExpiresAt,
		&created.CompletedAt,
		&created.Notes,
		&created.PaymentMethod,
		&created.PaymentStatus,
		&created.UPIRefNo,
		&created.PaymentVerifiedAt,
		&created.PaymentNotes,
		&created.CreatedAt,
		&created.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return nil, ErrUserNotFound
		}
		r.logger.Error("failed to insert reservation in tx", zap.Error(err))
		return nil, err
	}

	return created, nil
}

func (r *ReservationRepo) FindByID(ctx context.Context, id string) (*model.Reservation, error) {
	query := `
		SELECT r.id, r.reservation_number, COALESCE(r.user_id::text, ''), r.shop_id, COALESCE(r.product_id::text, ''), r.quantity, r.pickup_code,
		       r.status, r.expires_at, r.completed_at, COALESCE(r.notes, ''),
		       COALESCE(r.payment_method, 'PAY_AT_STORE'), COALESCE(r.payment_status, 'UNPAID'),
		       COALESCE(r.upi_ref_no, ''), r.payment_verified_at, COALESCE(r.payment_notes, ''),
		       r.created_at, r.updated_at,
		       COALESCE(s.name, 'Local Store') AS shop_name,
		       COALESCE(s.slug, '') AS shop_slug,
		       COALESCE(s.phone, '') AS shop_phone,
		       COALESCE(s.address, '') AS shop_address,
		       COALESCE(s.upi_id, '') AS shop_upi_id,
		       s.latitude, s.longitude,
		       COALESCE(p.name, 'Product Item') AS product_name,
		       COALESCE(p.slug, '') AS product_slug,
		       COALESCE(p.price, 0) AS product_price,
		       p.images AS product_images,
		       COALESCE(NULLIF(u.full_name, ''), 'Customer') AS customer_name,
		       COALESCE(u.phone, '') AS customer_phone
		FROM reservations r
		LEFT JOIN shops s ON r.shop_id = s.id
		LEFT JOIN products p ON r.product_id = p.id
		LEFT JOIN users u ON r.user_id = u.id
		WHERE (r.id::text = $1 OR r.reservation_number = $1 OR r.pickup_code = $1)
		LIMIT 1
	`
	res := &model.Reservation{}
	res.Shop = &model.Shop{}
	res.Product = &model.Product{}
	var productImagesBytes []byte

	err := r.db.QueryRow(ctx, query, id).Scan(
		&res.ID,
		&res.ReservationNumber,
		&res.UserID,
		&res.ShopID,
		&res.ProductID,
		&res.Quantity,
		&res.PickupCode,
		&res.Status,
		&res.ExpiresAt,
		&res.CompletedAt,
		&res.Notes,
		&res.PaymentMethod,
		&res.PaymentStatus,
		&res.UPIRefNo,
		&res.PaymentVerifiedAt,
		&res.PaymentNotes,
		&res.CreatedAt,
		&res.UpdatedAt,
		&res.Shop.Name,
		&res.Shop.Slug,
		&res.Shop.Phone,
		&res.Shop.Address,
		&res.ShopUPIID,
		&res.Shop.Latitude,
		&res.Shop.Longitude,
		&res.Product.Name,
		&res.Product.Slug,
		&res.Product.Price,
		&productImagesBytes,
		&res.CustomerName,
		&res.CustomerPhone,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReservationNotFound
		}
		return nil, err
	}

	if len(productImagesBytes) > 0 {
		_ = json.Unmarshal(productImagesBytes, &res.Product.Images)
	}

	res.Shop.ID = res.ShopID
	res.Product.ID = res.ProductID
	res.ProductName = res.Product.Name
	res.ProductPrice = res.Product.Price
	res.ProductImages = res.Product.Images
	if len(res.Product.Images) > 0 {
		res.ProductImage = res.Product.Images[0]
	}
	res.TotalAmount = res.Product.Price * float64(res.Quantity)

	if res.Status == "active" {
		rem := int(time.Until(res.ExpiresAt).Minutes())
		if rem < 0 {
			rem = 0
		}
		res.TimeRemainingMinutes = rem
	}

	enrichCustomerFromNotes(res)

	return res, nil
}

func (r *ReservationRepo) FindByUserID(ctx context.Context, userID string, filter dto.ReservationFilter) ([]*model.Reservation, int, error) {
	page := filter.Page
	if page < 1 {
		page = 1
	}
	limit := filter.Limit
	if limit < 1 || limit > 100 {
		limit = 50
	}
	offset := (page - 1) * limit

	var whereClauses []string
	args := []interface{}{userID}
	argIdx := 2

	whereClauses = append(whereClauses, "r.user_id = $1")

	if filter.Status != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("r.status = $%d", argIdx))
		args = append(args, strings.TrimSpace(filter.Status))
		argIdx++
	}

	whereSQL := strings.Join(whereClauses, " AND ")

	query := fmt.Sprintf(`
		SELECT r.id, r.reservation_number, COALESCE(r.user_id::text, ''), r.shop_id, COALESCE(r.product_id::text, ''), r.quantity, r.pickup_code,
		       r.status, r.expires_at, r.completed_at, COALESCE(r.notes, ''),
		       COALESCE(r.payment_method, 'PAY_AT_STORE'), COALESCE(r.payment_status, 'UNPAID'),
		       COALESCE(r.upi_ref_no, ''), r.payment_verified_at, COALESCE(r.payment_notes, ''),
		       r.created_at, r.updated_at,
		       COALESCE(s.name, 'Local Store') AS shop_name,
		       COALESCE(s.slug, '') AS shop_slug,
		       COALESCE(s.phone, '') AS shop_phone,
		       COALESCE(s.address, '') AS shop_address,
		       COALESCE(s.upi_id, '') AS shop_upi_id,
		       s.latitude, s.longitude,
		       COALESCE(p.name, 'Product Item') AS product_name,
		       COALESCE(p.slug, '') AS product_slug,
		       COALESCE(p.price, 0) AS product_price,
		       p.images AS product_images,
		       COUNT(*) OVER() AS total_count
		FROM reservations r
		LEFT JOIN shops s ON r.shop_id = s.id
		LEFT JOIN products p ON r.product_id = p.id
		WHERE %s
		ORDER BY (r.status = 'active' OR r.status = 'pending') DESC, r.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		r.logger.Error("failed to query user reservations", zap.Error(err))
		return nil, 0, err
	}
	defer rows.Close()

	reservations := make([]*model.Reservation, 0)
	totalCount := 0

	for rows.Next() {
		res := &model.Reservation{}
		res.Shop = &model.Shop{}
		res.Product = &model.Product{}
		var productImagesBytes []byte

		err := rows.Scan(
			&res.ID,
			&res.ReservationNumber,
			&res.UserID,
			&res.ShopID,
			&res.ProductID,
			&res.Quantity,
			&res.PickupCode,
			&res.Status,
			&res.ExpiresAt,
			&res.CompletedAt,
			&res.Notes,
			&res.PaymentMethod,
			&res.PaymentStatus,
			&res.UPIRefNo,
			&res.PaymentVerifiedAt,
			&res.PaymentNotes,
			&res.CreatedAt,
			&res.UpdatedAt,
			&res.Shop.Name,
			&res.Shop.Slug,
			&res.Shop.Phone,
			&res.Shop.Address,
			&res.ShopUPIID,
			&res.Shop.Latitude,
			&res.Shop.Longitude,
			&res.Product.Name,
			&res.Product.Slug,
			&res.Product.Price,
			&productImagesBytes,
			&totalCount,
		)
		if err != nil {
			r.logger.Error("failed to scan user reservation row", zap.Error(err))
			return nil, 0, err
		}

		if len(productImagesBytes) > 0 {
			_ = json.Unmarshal(productImagesBytes, &res.Product.Images)
		}

		res.Shop.ID = res.ShopID
		res.Product.ID = res.ProductID
		res.ProductName = res.Product.Name
		res.ProductPrice = res.Product.Price
		res.ProductImages = res.Product.Images
		if len(res.Product.Images) > 0 {
			res.ProductImage = res.Product.Images[0]
		}
		res.TotalAmount = res.Product.Price * float64(res.Quantity)

		if res.Status == "active" {
			rem := int(time.Until(res.ExpiresAt).Minutes())
			if rem < 0 {
				rem = 0
			}
			res.TimeRemainingMinutes = rem
		}

		reservations = append(reservations, res)
	}

	return reservations, totalCount, nil
}

func (r *ReservationRepo) FindByShopID(ctx context.Context, shopID string, filter dto.ReservationFilter) ([]*model.Reservation, int, error) {
	page := filter.Page
	if page < 1 {
		page = 1
	}
	limit := filter.Limit
	if limit < 1 || limit > 50 {
		limit = 10
	}
	offset := (page - 1) * limit

	var whereClauses []string
	args := []interface{}{shopID}
	argIdx := 2

	whereClauses = append(whereClauses, "r.shop_id = $1")

	if filter.Status != "" {
		st := strings.TrimSpace(filter.Status)
		if st == "active" || st == "pending" {
			whereClauses = append(whereClauses, "(r.status = 'active' OR r.status = 'pending')")
		} else {
			whereClauses = append(whereClauses, fmt.Sprintf("r.status = $%d", argIdx))
			args = append(args, st)
			argIdx++
		}
	}

	whereSQL := strings.Join(whereClauses, " AND ")

	query := fmt.Sprintf(`
		SELECT r.id, r.reservation_number, COALESCE(r.user_id::text, ''), r.shop_id, COALESCE(r.product_id::text, ''), r.quantity, r.pickup_code,
		       r.status, r.expires_at, r.completed_at, COALESCE(r.notes, ''),
		       COALESCE(r.payment_method, 'PAY_AT_STORE'), COALESCE(r.payment_status, 'UNPAID'),
		       COALESCE(r.upi_ref_no, ''), r.payment_verified_at, COALESCE(r.payment_notes, ''),
		       r.created_at, r.updated_at,
		       COALESCE(p.name, 'Product Item') AS product_name,
		       COALESCE(p.slug, '') AS product_slug,
		       COALESCE(p.price, 0) AS product_price,
		       COALESCE(p.sku, '') AS product_sku,
		       p.images AS product_images,
		       COALESCE(NULLIF(u.full_name, ''), 'Customer') AS customer_name,
		       COALESCE(u.phone, '') AS customer_phone,
		       COUNT(*) OVER() AS total_count
		FROM reservations r
		LEFT JOIN products p ON r.product_id = p.id
		LEFT JOIN users u ON r.user_id = u.id
		WHERE %s
		ORDER BY (r.payment_status = 'PENDING_VERIFICATION') DESC, (r.status = 'active' OR r.status = 'pending') DESC, r.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		r.logger.Error("failed to query shop reservations", zap.Error(err))
		return nil, 0, err
	}
	defer rows.Close()

	reservations := make([]*model.Reservation, 0)
	totalCount := 0

	for rows.Next() {
		res := &model.Reservation{}
		res.Product = &model.Product{}
		var productImagesBytes []byte

		err := rows.Scan(
			&res.ID,
			&res.ReservationNumber,
			&res.UserID,
			&res.ShopID,
			&res.ProductID,
			&res.Quantity,
			&res.PickupCode,
			&res.Status,
			&res.ExpiresAt,
			&res.CompletedAt,
			&res.Notes,
			&res.PaymentMethod,
			&res.PaymentStatus,
			&res.UPIRefNo,
			&res.PaymentVerifiedAt,
			&res.PaymentNotes,
			&res.CreatedAt,
			&res.UpdatedAt,
			&res.Product.Name,
			&res.Product.Slug,
			&res.Product.Price,
			&res.Product.SKU,
			&productImagesBytes,
			&res.CustomerName,
			&res.CustomerPhone,
			&totalCount,
		)
		if err != nil {
			r.logger.Error("failed to scan shop reservation row", zap.Error(err))
			return nil, 0, err
		}

		if len(productImagesBytes) > 0 {
			_ = json.Unmarshal(productImagesBytes, &res.Product.Images)
		}

		res.Product.ID = res.ProductID
		res.ProductName = res.Product.Name
		res.ProductPrice = res.Product.Price
		res.ProductImages = res.Product.Images
		if len(res.Product.Images) > 0 {
			res.ProductImage = res.Product.Images[0]
		}
		res.ProductSKU = res.Product.SKU
		res.TotalAmount = res.Product.Price * float64(res.Quantity)

		if res.Status == "active" || res.Status == "pending" {
			rem := int(time.Until(res.ExpiresAt).Minutes())
			if rem < 0 {
				rem = 0
			}
			res.TimeRemainingMinutes = rem
		}

		enrichCustomerFromNotes(res)

		reservations = append(reservations, res)
	}

	return reservations, totalCount, nil
}

func (r *ReservationRepo) VerifyAndCompleteWithTx(ctx context.Context, tx pgx.Tx, shopID, code, resNumber string) (*model.Reservation, error) {
	cleanCode := strings.TrimSpace(code)
	cleanResNum := strings.TrimSpace(resNumber)
	unhashedCode := strings.TrimPrefix(cleanCode, "#")

	query := `
		UPDATE reservations
		SET status = 'completed', completed_at = NOW(), updated_at = NOW()
		WHERE shop_id = $1
		  AND (status = 'active' OR status = 'pending')
		  AND expires_at >= NOW()
		  AND (
		      pickup_code = $2 
		      OR pickup_code = $3
		      OR REPLACE(pickup_code, '#', '') = $3
		      OR reservation_number = $4
		      OR reservation_number = $2
		      OR id::text = $2
		      OR id::text = $4
		  )
		RETURNING id, reservation_number, user_id, shop_id, product_id, quantity, pickup_code,
		          status, expires_at, completed_at, COALESCE(notes, ''),
		          COALESCE(payment_method, 'PAY_AT_STORE'), COALESCE(payment_status, 'UNPAID'),
		          COALESCE(upi_ref_no, ''), payment_verified_at, COALESCE(payment_notes, ''),
		          created_at, updated_at
	`
	res := &model.Reservation{}
	err := tx.QueryRow(ctx, query, shopID, cleanCode, unhashedCode, cleanResNum).Scan(
		&res.ID,
		&res.ReservationNumber,
		&res.UserID,
		&res.ShopID,
		&res.ProductID,
		&res.Quantity,
		&res.PickupCode,
		&res.Status,
		&res.ExpiresAt,
		&res.CompletedAt,
		&res.Notes,
		&res.PaymentMethod,
		&res.PaymentStatus,
		&res.UPIRefNo,
		&res.PaymentVerifiedAt,
		&res.PaymentNotes,
		&res.CreatedAt,
		&res.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReservationNotFound
		}
		return nil, err
	}

	// Actual sale complete: reduce total inventory and reserved inventory
	if res.ProductID != "" {
		invQuery := `
			UPDATE inventory
			SET quantity = GREATEST(0, quantity - $1),
			    reserved_quantity = GREATEST(0, reserved_quantity - $1)
			WHERE product_id = $2
		`
		if _, err := tx.Exec(ctx, invQuery, res.Quantity, res.ProductID); err != nil {
			return nil, err
		}
	}

	return res, nil
}

func (r *ReservationRepo) CancelWithTx(ctx context.Context, tx pgx.Tx, id string, userID, shopID string) (*model.Reservation, error) {
	cleanID := strings.TrimSpace(id)
	unhashedID := strings.TrimPrefix(cleanID, "#")

	var whereClause string
	args := []interface{}{cleanID, unhashedID}

	if userID != "" {
		whereClause = "WHERE (id::text = $1 OR reservation_number = $1 OR pickup_code = $1 OR pickup_code = $2) AND user_id = $3 AND (status = 'active' OR status = 'pending')"
		args = append(args, userID)
	} else if shopID != "" {
		whereClause = "WHERE (id::text = $1 OR reservation_number = $1 OR pickup_code = $1 OR pickup_code = $2) AND shop_id = $3 AND (status = 'active' OR status = 'pending')"
		args = append(args, shopID)
	} else {
		whereClause = "WHERE (id::text = $1 OR reservation_number = $1 OR pickup_code = $1 OR pickup_code = $2) AND (status = 'active' OR status = 'pending')"
	}

	query := fmt.Sprintf(`
		UPDATE reservations
		SET status = 'cancelled', updated_at = NOW()
		%s
		RETURNING id, reservation_number, user_id, shop_id, product_id, quantity, pickup_code,
		          status, expires_at, completed_at, COALESCE(notes, ''), created_at, updated_at
	`, whereClause)

	res := &model.Reservation{}
	err := tx.QueryRow(ctx, query, args...).Scan(
		&res.ID,
		&res.ReservationNumber,
		&res.UserID,
		&res.ShopID,
		&res.ProductID,
		&res.Quantity,
		&res.PickupCode,
		&res.Status,
		&res.ExpiresAt,
		&res.CompletedAt,
		&res.Notes,
		&res.CreatedAt,
		&res.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReservationNotFound
		}
		return nil, err
	}

	// Release reserved inventory
	if res.ProductID != "" {
		invQuery := `
			UPDATE inventory
			SET reserved_quantity = GREATEST(0, reserved_quantity - $1)
			WHERE product_id = $2
		`
		if _, err := tx.Exec(ctx, invQuery, res.Quantity, res.ProductID); err != nil {
			return nil, err
		}
	}

	return res, nil
}

// SubmitUPIProofWithTx records a customer-submitted UTR reference for an active UPI_QR reservation.
func (r *ReservationRepo) SubmitUPIProofWithTx(ctx context.Context, tx pgx.Tx, id, userID, upiRefNo, notes string) (*model.Reservation, error) {
	query := `
		UPDATE reservations
		SET upi_ref_no = $1,
		    payment_status = 'PENDING_VERIFICATION',
		    payment_notes = $2,
		    updated_at = NOW()
		WHERE (id::text = $3 OR reservation_number = $3)
		  AND user_id = $4
		  AND (status = 'active' OR status = 'pending')
		  AND payment_method = 'UPI_QR'
		  AND payment_status IN ('PAYMENT_PENDING', 'REJECTED')
		RETURNING id, reservation_number, COALESCE(user_id::text, ''), shop_id, COALESCE(product_id::text, ''), quantity, pickup_code,
		          status, expires_at, completed_at, COALESCE(notes, ''),
		          COALESCE(payment_method, 'UPI_QR'), COALESCE(payment_status, 'PENDING_VERIFICATION'),
		          COALESCE(upi_ref_no, ''), payment_verified_at, COALESCE(payment_notes, ''),
		          created_at, updated_at
	`
	res := &model.Reservation{}
	err := tx.QueryRow(ctx, query, strings.TrimSpace(upiRefNo), strings.TrimSpace(notes), strings.TrimSpace(id), userID).Scan(
		&res.ID,
		&res.ReservationNumber,
		&res.UserID,
		&res.ShopID,
		&res.ProductID,
		&res.Quantity,
		&res.PickupCode,
		&res.Status,
		&res.ExpiresAt,
		&res.CompletedAt,
		&res.Notes,
		&res.PaymentMethod,
		&res.PaymentStatus,
		&res.UPIRefNo,
		&res.PaymentVerifiedAt,
		&res.PaymentNotes,
		&res.CreatedAt,
		&res.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrDuplicateUPIRef
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidPaymentState
		}
		return nil, err
	}
	return res, nil
}

// VerifyUPIPaymentWithTx lets the merchant approve or reject a customer's submitted UPI UTR proof.
func (r *ReservationRepo) VerifyUPIPaymentWithTx(ctx context.Context, tx pgx.Tx, id, shopID, action, notes string) (*model.Reservation, error) {
	newStatus := "REJECTED"
	verifiedExpr := "NULL"
	if strings.ToUpper(strings.TrimSpace(action)) == "APPROVE" {
		newStatus = "VERIFIED"
		verifiedExpr = "NOW()"
	}

	query := fmt.Sprintf(`
		UPDATE reservations
		SET payment_status = $1,
		    payment_verified_at = %s,
		    payment_notes = $2,
		    updated_at = NOW()
		WHERE (id::text = $3 OR reservation_number = $3)
		  AND shop_id = $4
		  AND (status = 'active' OR status = 'pending')
		  AND payment_method = 'UPI_QR'
		  AND payment_status = 'PENDING_VERIFICATION'
		RETURNING id, reservation_number, COALESCE(user_id::text, ''), shop_id, COALESCE(product_id::text, ''), quantity, pickup_code,
		          status, expires_at, completed_at, COALESCE(notes, ''),
		          COALESCE(payment_method, 'UPI_QR'), COALESCE(payment_status, 'PENDING_VERIFICATION'),
		          COALESCE(upi_ref_no, ''), payment_verified_at, COALESCE(payment_notes, ''),
		          created_at, updated_at
	`, verifiedExpr)

	res := &model.Reservation{}
	err := tx.QueryRow(ctx, query, newStatus, strings.TrimSpace(notes), strings.TrimSpace(id), shopID).Scan(
		&res.ID,
		&res.ReservationNumber,
		&res.UserID,
		&res.ShopID,
		&res.ProductID,
		&res.Quantity,
		&res.PickupCode,
		&res.Status,
		&res.ExpiresAt,
		&res.CompletedAt,
		&res.Notes,
		&res.PaymentMethod,
		&res.PaymentStatus,
		&res.UPIRefNo,
		&res.PaymentVerifiedAt,
		&res.PaymentNotes,
		&res.CreatedAt,
		&res.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidPaymentState
		}
		return nil, err
	}
	return res, nil
}

func enrichCustomerFromNotes(res *model.Reservation) {
	if res == nil || res.Notes == "" {
		return
	}
	re := regexp.MustCompile(`Customer:\s*([^|\(\n\r]+)(?:\(([^)]+)\))?`)
	matches := re.FindStringSubmatch(res.Notes)
	if len(matches) > 1 {
		name := strings.TrimSpace(matches[1])
		if name != "" && (res.CustomerName == "" || res.CustomerName == "Customer") {
			res.CustomerName = name
		}
	}
	if len(matches) > 2 {
		phone := strings.TrimSpace(matches[2])
		if phone != "" && res.CustomerPhone == "" {
			res.CustomerPhone = phone
		}
	}
}
