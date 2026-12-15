// Package repository handle db query.
package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/model"
	"shopMe/internal/utils"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

var (
	ErrBillNotFound       = errors.New("bill not found")
	ErrParkedBillNotFound = errors.New("parked bill not found")
)

type POSRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

func NewPOSRepo(db *pgxpool.Pool, logger *zap.Logger) *POSRepo {
	return &POSRepo{
		db:     db,
		logger: logger,
	}
}

func (r *POSRepo) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return r.db.Begin(ctx)
}

// FindBillByIdempotencyKey returns an existing POS bill if the same idempotency_key was already processed for this shop.
func (r *POSRepo) FindBillByIdempotencyKey(ctx context.Context, shopID, idempotencyKey string) (*model.POSBill, error) {
	cleanKey := strings.TrimSpace(idempotencyKey)
	if cleanKey == "" {
		return nil, ErrBillNotFound
	}
	var billNumber string
	err := r.db.QueryRow(ctx,
		`SELECT bill_number FROM pos_bills WHERE shop_id = $1 AND idempotency_key = $2 LIMIT 1`,
		shopID, cleanKey,
	).Scan(&billNumber)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBillNotFound
		}
		return nil, err
	}
	return r.GetBillByNumber(ctx, billNumber)
}

// RedeemCreditNoteWithTx validates and redeems a store credit note inside an active transaction, returning the amount applied.
func (r *POSRepo) RedeemCreditNoteWithTx(ctx context.Context, tx pgx.Tx, shopID, code string, maxApplicable float64, billID string) (float64, error) {
	cleanCode := strings.TrimSpace(code)
	if cleanCode == "" || maxApplicable <= 0 {
		return 0, nil
	}

	var id string
	var refundAmt, redeemedAmt float64
	var isRedeemed bool
	err := tx.QueryRow(ctx, `
		SELECT id, COALESCE(refund_amount, 0), COALESCE(redeemed_amount, 0), COALESCE(is_redeemed, false)
		FROM product_returns
		WHERE shop_id = $1 AND UPPER(TRIM(credit_note_code)) = UPPER($2)
		LIMIT 1
		FOR UPDATE
	`, shopID, cleanCode).Scan(&id, &refundAmt, &redeemedAmt, &isRedeemed)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, fmt.Errorf("credit note '%s' not found", cleanCode)
		}
		return 0, err
	}

	remaining := math.Round((refundAmt-redeemedAmt)*100) / 100
	if isRedeemed || remaining <= 0 {
		return 0, fmt.Errorf("credit note '%s' has already been fully redeemed", cleanCode)
	}

	applied := math.Min(remaining, maxApplicable)
	applied = math.Round(applied*100) / 100
	newRedeemed := math.Round((redeemedAmt+applied)*100) / 100
	fullyUsed := newRedeemed >= refundAmt-0.01

	_, err = tx.Exec(ctx, `
		UPDATE product_returns
		SET redeemed_amount = $1,
		    is_redeemed = $2,
		    redeemed_bill_id = NULLIF($3, '')::uuid,
		    redeemed_at = NOW()
		WHERE id = $4
	`, newRedeemed, fullyUsed, billID, id)
	if err != nil {
		return 0, fmt.Errorf("failed to redeem credit note: %w", err)
	}
	return applied, nil
}

func (r *POSRepo) CreateSaleWithTx(ctx context.Context, tx pgx.Tx, bill *model.POSBill, pointsToRedeem int) (*model.POSBill, int, int, error) {
	// 1. Check if customer phone matches a registered user for loyalty points
	var customerUserID *string
	pointsAwarded := 0
	actualPointsRedeemed := 0

	cleanPhone := strings.TrimSpace(bill.CustomerPhone)
	if cleanPhone != "" {
		var uid string
		var currentPoints int
		userQuery := `SELECT id, COALESCE(loyalty_points, 0) FROM users WHERE phone = $1 OR email = $1 LIMIT 1 FOR UPDATE`
		if err := tx.QueryRow(ctx, userQuery, cleanPhone).Scan(&uid, &currentPoints); err == nil && uid != "" {
			customerUserID = &uid
			bill.CustomerUserID = &uid

			// Redeem loyalty points if requested
			if pointsToRedeem > 0 {
				if pointsToRedeem > currentPoints {
					actualPointsRedeemed = currentPoints
				} else {
					actualPointsRedeemed = pointsToRedeem
				}
				if actualPointsRedeemed > 0 {
					if _, err := tx.Exec(ctx, `UPDATE users SET loyalty_points = loyalty_points - $1 WHERE id = $2 AND loyalty_points >= $1`, actualPointsRedeemed, uid); err != nil {
						return nil, 0, 0, fmt.Errorf("failed to redeem loyalty points: %w", err)
					}
				}
			}

			// 1 point awarded per Rs 20 spent
			pointsAwarded = int(bill.TotalAmount / 20)
			if pointsAwarded > 0 {
				if _, err := tx.Exec(ctx, `UPDATE users SET loyalty_points = loyalty_points + $1 WHERE id = $2`, pointsAwarded, uid); err != nil {
					return nil, 0, 0, fmt.Errorf("failed to award loyalty points: %w", err)
				}
			}
		}
	}

	// 2. Insert Bill header (explicit UTC timestamp so TIMESTAMP/TIMESTAMPTZ never double-shifts)
	nowUTC := time.Now().UTC()
	var idempParam interface{} = nil
	if cleanKey := strings.TrimSpace(bill.IdempotencyKey); cleanKey != "" {
		idempParam = cleanKey
	}
	billQuery := `
		INSERT INTO pos_bills (
			shop_id, bill_number, idempotency_key, customer_phone, customer_user_id,
			subtotal, discount_amount, tax_amount, cgst_amount, sgst_amount,
			credit_note_code, credit_note_amount, total_savings,
			total_amount, total_cost, payment_method,
			cash_amount, online_amount, khata_amount, created_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
		RETURNING id, created_at
	`
	err := tx.QueryRow(
		ctx,
		billQuery,
		bill.ShopID,
		bill.BillNumber,
		idempParam,
		cleanPhone,
		customerUserID,
		bill.Subtotal,
		bill.DiscountAmount,
		bill.TaxAmount,
		bill.CGSTAmount,
		bill.SGSTAmount,
		bill.CreditNoteCode,
		bill.CreditNoteAmount,
		bill.TotalSavings,
		bill.TotalAmount,
		bill.TotalCost,
		bill.PaymentMethod,
		bill.CashAmount,
		bill.OnlineAmount,
		bill.KhataAmount,
		nowUTC,
	).Scan(&bill.ID, &bill.CreatedAt)
	if err != nil {
		r.logger.Error("failed to create pos bill in tx", zap.Error(err))
		return nil, 0, 0, err
	}

	// 3. Insert Bill items and deduct stock
	// Deadlock Prevention Guardrail: Sort items deterministically by ProductID ascending
	// so concurrent transactions across multiple counters acquire row locks in the exact same order.
	sort.SliceStable(bill.Items, func(i, j int) bool {
		return bill.Items[i].ProductID < bill.Items[j].ProductID
	})

	itemInsertQuery := `
		INSERT INTO pos_bill_items (bill_id, product_id, product_name, product_sku, quantity, unit_label, unit_price, unit_cost, gst_rate, hsn_code, tax_amount, mrp_savings, total_price)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING id
	`
	stockDeductQuery := `
		UPDATE inventory
		SET quantity = quantity - $1::numeric(10,3), updated_at = NOW()
		WHERE product_id = $2 AND (quantity - reserved_quantity) >= $1::numeric(10,3)
		RETURNING quantity::float8
	`

	// Batch insert Bill items and deduct stock in a single network round-trip
	batch := &pgx.Batch{}
	for _, item := range bill.Items {
		item.BillID = bill.ID
		var pidParam interface{} = nil
		trimmedPID := strings.TrimSpace(item.ProductID)
		if trimmedPID != "" && !strings.HasPrefix(trimmedPID, "custom_") {
			pidParam = trimmedPID
		}
		unitLabel := strings.TrimSpace(item.UnitLabel)
		if unitLabel == "" {
			unitLabel = "pcs"
		}
		deductQty := math.Round(item.Quantity*1000) / 1000
		if pidParam != nil && deductQty <= 0 {
			return nil, 0, 0, fmt.Errorf("invalid quantity %.3g for '%s'", item.Quantity, item.ProductName)
		}
		batch.Queue(itemInsertQuery, item.BillID, pidParam, item.ProductName, item.ProductSKU, deductQty, unitLabel, item.UnitPrice, item.UnitCost, item.GSTRate, item.HSNCode, item.TaxAmount, item.MRPSavings, item.TotalPrice)
		if pidParam != nil {
			batch.Queue(stockDeductQuery, deductQty, pidParam)
		}
	}

	br := tx.SendBatch(ctx, batch)

	for _, item := range bill.Items {
		if err := br.QueryRow().Scan(&item.ID); err != nil {
			_ = br.Close()
			r.logger.Error("failed to insert pos bill item in batch", zap.Error(err))
			return nil, 0, 0, err
		}
		trimmedPID := strings.TrimSpace(item.ProductID)
		if trimmedPID != "" && !strings.HasPrefix(trimmedPID, "custom_") {
			var remStock float64
			if err := br.QueryRow().Scan(&remStock); err != nil {
				_ = br.Close()
				if errors.Is(err, pgx.ErrNoRows) {
					var availStock float64
					_ = tx.QueryRow(ctx, `SELECT GREATEST(0, COALESCE(quantity, 0) - COALESCE(reserved_quantity, 0))::float8 FROM inventory WHERE product_id = $1`, trimmedPID).Scan(&availStock)
					unitLabel := strings.TrimSpace(item.UnitLabel)
					if unitLabel == "" {
						unitLabel = "pcs"
					}
					return nil, 0, 0, fmt.Errorf("%w: '%s' (requested %.3g %s, available %.3g %s)", ErrInsufficientStock, item.ProductName, item.Quantity, unitLabel, availStock, unitLabel)
				}
				r.logger.Error("failed to deduct inventory on pos sale in batch", zap.Error(err), zap.String("product_id", item.ProductID))
				return nil, 0, 0, err
			}
			item.RemainingStock = remStock
		}
	}
	if err := br.Close(); err != nil {
		return nil, 0, 0, err
	}

	// 4. FEFO Batch Deduction: only run when the product actually has track_expiry enabled
	for _, item := range bill.Items {
		if !item.TrackExpiry {
			continue
		}
		trimmedPID := strings.TrimSpace(item.ProductID)
		if trimmedPID != "" && !strings.HasPrefix(trimmedPID, "custom_") && item.Quantity > 0 {
			if err := deductBatchesFEFOWithTx(ctx, tx, bill.ShopID, trimmedPID, int(math.Ceil(item.Quantity))); err != nil {
				r.logger.Warn("FEFO batch deduction warning", zap.Error(err), zap.String("product_id", trimmedPID))
			}
		}
	}

	bill.NetProfit = bill.TotalAmount - bill.TotalCost
	return bill, pointsAwarded, actualPointsRedeemed, nil
}

// deductBatchesFEFOWithTx deducts sold quantity from product_batches ordered by earliest expiry_date (FEFO).
// No-op when the product has no active batch records.
func deductBatchesFEFOWithTx(ctx context.Context, tx pgx.Tx, shopID, productID string, qtyNeeded int) error {
	if qtyNeeded <= 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id, quantity
		FROM product_batches
		WHERE shop_id = $1 AND product_id = $2 AND quantity > 0 AND status IN ('ACTIVE', 'NEAR_EXPIRY')
		ORDER BY expiry_date ASC, created_at ASC
		FOR UPDATE
	`, shopID, productID)
	if err != nil {
		return err
	}

	type batchLot struct {
		id  string
		qty int
	}
	var lots []batchLot
	for rows.Next() {
		var l batchLot
		if scanErr := rows.Scan(&l.id, &l.qty); scanErr == nil {
			lots = append(lots, l)
		}
	}
	rows.Close()

	if len(lots) == 0 {
		return nil
	}

	remaining := qtyNeeded
	for _, l := range lots {
		if remaining <= 0 {
			break
		}
		take := l.qty
		if take > remaining {
			take = remaining
		}
		newQty := l.qty - take
		newStatus := ""
		if newQty == 0 {
			newStatus = "SOLD_OUT"
		}
		if newStatus != "" {
			if _, err := tx.Exec(ctx, `UPDATE product_batches SET quantity = $1, status = $2, updated_at = NOW() WHERE id = $3`, newQty, newStatus, l.id); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `UPDATE product_batches SET quantity = $1, updated_at = NOW() WHERE id = $2`, newQty, l.id); err != nil {
				return err
			}
		}
		remaining -= take
	}
	return nil
}

func (r *POSRepo) GetDailySummary(ctx context.Context, shopID string, date time.Time) (*model.DailySalesSummary, error) {
	startOfDay, endOfDay := utils.IndianDayBounds(date)

	// BUG-FIX: Previous query matched only payment_method='cash'/'upi'/'card' for breakdowns.
	// When a split payment is made (payment_method='split'), the sub-amounts (cash_amount, online_amount)
	// were entirely missed — breakdown summed to 0 even though total_revenue was correct.
	// Fix: Use the actual split columns (cash_amount, online_amount) when payment_method='split'.
	query := `
		SELECT 
			COUNT(id) AS total_bills,
			COALESCE(SUM(GREATEST(0, total_amount - COALESCE(refunded_amount, 0))), 0.0) AS total_revenue,
			COALESCE(SUM(total_cost), 0.0) AS total_cost,
			COALESCE(SUM(CASE
				WHEN payment_method = 'cash' THEN GREATEST(0, total_amount - COALESCE(refunded_amount, 0))
				WHEN payment_method = 'split' AND COALESCE(cash_amount, 0) > 0 THEN COALESCE(cash_amount, 0)
				ELSE 0
			END), 0.0) AS cash_total,
			COALESCE(SUM(CASE
				WHEN payment_method IN ('upi', 'online') THEN GREATEST(0, total_amount - COALESCE(refunded_amount, 0))
				WHEN payment_method = 'split' AND COALESCE(online_amount, 0) > 0 THEN COALESCE(online_amount, 0)
				ELSE 0
			END), 0.0) AS upi_total,
			COALESCE(SUM(CASE
				WHEN payment_method = 'card' THEN GREATEST(0, total_amount - COALESCE(refunded_amount, 0))
				ELSE 0
			END), 0.0) AS card_total
		FROM pos_bills
		WHERE shop_id = $1 AND COALESCE(status, 'completed') NOT IN ('cancelled', 'returned') AND GREATEST(0, total_amount - COALESCE(refunded_amount, 0)) > 0 AND created_at >= $2 AND created_at < $3
	`
	summary := &model.DailySalesSummary{
		Date: date.Format("02-Jan-2006"),
	}

	err := r.db.QueryRow(ctx, query, shopID, startOfDay, endOfDay).Scan(
		&summary.TotalBills,
		&summary.TotalRevenue,
		&summary.TotalCost,
		&summary.CashTotal,
		&summary.UPITotal,
		&summary.CardTotal,
	)
	if err != nil {
		r.logger.Error("failed to get daily pos summary", zap.Error(err))
		return nil, err
	}

	summary.TotalProfit = summary.TotalRevenue - summary.TotalCost
	return summary, nil
}

type posQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (r *POSRepo) GetBillByNumber(ctx context.Context, billNumber string) (*model.POSBill, error) {
	return r.getBillByNumberWithQuerier(ctx, r.db, billNumber, false)
}

func (r *POSRepo) getBillByNumberWithQuerier(ctx context.Context, q posQuerier, billNumber string, forUpdate bool) (*model.POSBill, error) {
	lockClause := ""
	if forUpdate {
		lockClause = " FOR UPDATE OF b"
	}
	billQuery := fmt.Sprintf(`
		SELECT b.id, b.shop_id, b.bill_number, COALESCE(b.idempotency_key, ''), COALESCE(b.customer_phone, ''), b.customer_user_id,
		       b.subtotal, b.discount_amount, COALESCE(b.tax_amount, 0), COALESCE(b.cgst_amount, 0), COALESCE(b.sgst_amount, 0),
		       COALESCE(b.credit_note_code, ''), COALESCE(b.credit_note_amount, 0), COALESCE(b.total_savings, 0),
		       b.total_amount, b.total_cost, b.payment_method,
		       COALESCE(b.cash_amount, 0), COALESCE(b.online_amount, 0), COALESCE(b.khata_amount, 0),
		       COALESCE(b.refunded_amount, 0), COALESCE(b.status, 'completed'), b.created_at,
		       s.name AS shop_name, s.address AS shop_address, s.phone AS shop_phone, s.whatsapp_number AS shop_whatsapp,
		       COALESCE(s.upi_id, ''), COALESCE(s.gst_mode, 'non_gst'), COALESCE(s.gstin, '')
		FROM pos_bills b
		JOIN shops s ON b.shop_id = s.id
		WHERE b.bill_number = $1
		LIMIT 1%s
	`, lockClause)
	bill := &model.POSBill{}
	bill.Shop = &model.Shop{}

	err := q.QueryRow(ctx, billQuery, strings.TrimSpace(billNumber)).Scan(
		&bill.ID,
		&bill.ShopID,
		&bill.BillNumber,
		&bill.IdempotencyKey,
		&bill.CustomerPhone,
		&bill.CustomerUserID,
		&bill.Subtotal,
		&bill.DiscountAmount,
		&bill.TaxAmount,
		&bill.CGSTAmount,
		&bill.SGSTAmount,
		&bill.CreditNoteCode,
		&bill.CreditNoteAmount,
		&bill.TotalSavings,
		&bill.TotalAmount,
		&bill.TotalCost,
		&bill.PaymentMethod,
		&bill.CashAmount,
		&bill.OnlineAmount,
		&bill.KhataAmount,
		&bill.RefundedAmount,
		&bill.Status,
		&bill.CreatedAt,
		&bill.Shop.Name,
		&bill.Shop.Address,
		&bill.Shop.Phone,
		&bill.Shop.WhatsAppNumber,
		&bill.Shop.UPIID,
		&bill.Shop.GSTMode,
		&bill.Shop.GSTIN,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBillNotFound
		}
		return nil, err
	}

	bill.NetProfit = bill.TotalAmount - bill.RefundedAmount - bill.TotalCost

	// Fetch items
	itemsQuery := `
		SELECT id, bill_id, COALESCE(product_id::text, ''), product_name, COALESCE(product_sku, ''),
		       quantity::float8, COALESCE(returned_quantity, 0)::float8, COALESCE(unit_label, 'pcs'),
		       unit_price, unit_cost, COALESCE(gst_rate, 0)::float8, COALESCE(hsn_code, ''),
		       COALESCE(tax_amount, 0)::float8, COALESCE(mrp_savings, 0)::float8, total_price
		FROM pos_bill_items
		WHERE bill_id = $1
		ORDER BY id ASC
	`
	rows, err := q.Query(ctx, itemsQuery, bill.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		item := &model.POSBillItem{}
		err := rows.Scan(
			&item.ID,
			&item.BillID,
			&item.ProductID,
			&item.ProductName,
			&item.ProductSKU,
			&item.Quantity,
			&item.ReturnedQuantity,
			&item.UnitLabel,
			&item.UnitPrice,
			&item.UnitCost,
			&item.GSTRate,
			&item.HSNCode,
			&item.TaxAmount,
			&item.MRPSavings,
			&item.TotalPrice,
		)
		if err != nil {
			return nil, err
		}
		bill.Items = append(bill.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return bill, nil
}

// CancelBill voids a completed POS bill, restocks inventory, and adjusts Khata balance if credit sale.
func (r *POSRepo) CancelBill(ctx context.Context, shopID, billNumber, reason string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin tx for cancel bill: %w", err)
	}
	defer tx.Rollback(ctx)

	// 1. Fetch existing bill
	var billID, status, customerPhone, paymentMethod string
	var totalAmount, khataAmount float64
	query := `
		SELECT id, COALESCE(status, 'completed'), COALESCE(customer_phone, ''), payment_method, total_amount, COALESCE(khata_amount, 0)
		FROM pos_bills
		WHERE shop_id = $1 AND bill_number = $2
		FOR UPDATE
	`
	err = tx.QueryRow(ctx, query, shopID, strings.TrimSpace(billNumber)).Scan(
		&billID, &status, &customerPhone, &paymentMethod, &totalAmount, &khataAmount,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBillNotFound
		}
		return err
	}

	if status == "cancelled" {
		return errors.New("bill is already cancelled")
	}

	// 2. Mark bill as cancelled
	updateBillQuery := `
		UPDATE pos_bills
		SET status = 'cancelled', cancellation_reason = $1, cancelled_at = NOW()
		WHERE id = $2
	`
	if _, err := tx.Exec(ctx, updateBillQuery, reason, billID); err != nil {
		return fmt.Errorf("failed to mark bill as cancelled: %w", err)
	}

	// 3. Fetch bill items & restock only unreturned inventory
	itemsQuery := `
		SELECT product_id, GREATEST(0, quantity - COALESCE(returned_quantity, 0))::float8
		FROM pos_bill_items
		WHERE bill_id = $1 AND product_id IS NOT NULL
	`
	rows, err := tx.Query(ctx, itemsQuery, billID)
	if err != nil {
		return fmt.Errorf("failed to query bill items for cancel: %w", err)
	}

	type restockItem struct {
		productID string
		quantity  float64
	}
	var itemsToRestock []restockItem
	for rows.Next() {
		var pid string
		var qty float64
		if err := rows.Scan(&pid, &qty); err == nil && pid != "" && !strings.HasPrefix(pid, "custom_") && qty > 0 {
			itemsToRestock = append(itemsToRestock, restockItem{productID: pid, quantity: qty})
		}
	}
	rows.Close()

	for _, item := range itemsToRestock {
		restockQuery := `
			UPDATE inventory
			SET quantity = quantity + $1::numeric(10,3), updated_at = NOW()
			WHERE product_id = $2
		`
		if _, err := tx.Exec(ctx, restockQuery, item.quantity, item.productID); err != nil {
			r.logger.Error("failed to restock inventory on bill cancellation", zap.Error(err), zap.String("product_id", item.productID))
			return fmt.Errorf("failed to restock inventory for product %s: %w", item.productID, err)
		}
	}

	// 4. If Khata credit sale, adjust customer khata balance
	if (paymentMethod == "khata" || paymentMethod == "credit" || khataAmount > 0) && customerPhone != "" {
		deductKhata := khataAmount
		if deductKhata <= 0 {
			deductKhata = totalAmount
		}
		khataAdjustQuery := `
			UPDATE customer_khata
			SET total_credit = GREATEST(0, total_credit - $1), updated_at = NOW()
			WHERE shop_id = $2 AND (customer_phone = $3 OR customer_mobile = $3)
		`
		if _, err := tx.Exec(ctx, khataAdjustQuery, deductKhata, shopID, customerPhone); err != nil {
			return fmt.Errorf("failed to adjust khata on bill cancellation: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit bill cancellation: %w", err)
	}

	return nil
}

// GetCustomerCreditStatus checks a customer's registered name, current balance, and credit limit.
func (r *POSRepo) GetCustomerCreditStatus(ctx context.Context, shopID, phone string) (string, float64, float64, error) {
	clean := strings.TrimSpace(phone)
	if clean == "" {
		return "", 0, 0, nil
	}

	query := `
		SELECT COALESCE(customer_name, ''), COALESCE(total_credit, 0), COALESCE(credit_limit, 0)
		FROM customer_khata
		WHERE shop_id = $1 AND (customer_phone = $2 OR customer_mobile = $2)
		LIMIT 1
	`
	var name string
	var balance, limit float64
	err := r.db.QueryRow(ctx, query, shopID, clean).Scan(&name, &balance, &limit)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", 0, 0, nil
		}
		return "", 0, 0, err
	}
	return name, balance, limit, nil
}

// GetDailyCloseReport computes counter sales, khata debt repayments, cash expenses, and exact expected drawer cash.
func (r *POSRepo) GetDailyCloseReport(ctx context.Context, shopID string, targetDate time.Time) (*dto.DailyCloseReport, error) {
	startOfDay, endOfDay := utils.IndianDayBounds(targetDate)
	dateStr := targetDate.Format("2006-01-02")

	query := `
		WITH pos_summary AS (
			SELECT
				COALESCE(SUM(CASE WHEN cash_amount > 0 THEN GREATEST(0, cash_amount - COALESCE(refunded_amount, 0)) WHEN payment_method = 'cash' THEN GREATEST(0, total_amount - COALESCE(refunded_amount, 0)) ELSE 0 END), 0) AS cash_sales,
				COALESCE(SUM(CASE WHEN online_amount > 0 THEN GREATEST(0, online_amount - COALESCE(refunded_amount, 0)) WHEN payment_method IN ('upi', 'online', 'card') THEN GREATEST(0, total_amount - COALESCE(refunded_amount, 0)) ELSE 0 END), 0) AS upi_sales,
				COALESCE(SUM(CASE WHEN payment_method = 'card' THEN GREATEST(0, total_amount - COALESCE(refunded_amount, 0)) ELSE 0 END), 0) AS card_sales,
				COALESCE(SUM(CASE WHEN khata_amount > 0 THEN GREATEST(0, khata_amount - COALESCE(refunded_amount, 0)) WHEN payment_method IN ('credit', 'khata') THEN GREATEST(0, total_amount - COALESCE(refunded_amount, 0)) ELSE 0 END), 0) AS credit_given,
				COALESCE(SUM(GREATEST(0, total_amount - COALESCE(refunded_amount, 0))), 0) AS total_gross_sales,
				COUNT(*) AS total_bills_count
			FROM pos_bills
			WHERE shop_id = $1 AND created_at >= $2 AND created_at < $3 AND COALESCE(status, 'completed') NOT IN ('cancelled', 'returned') AND GREATEST(0, total_amount - COALESCE(refunded_amount, 0)) > 0
		),
		khata_summary AS (
			SELECT
				COALESCE(SUM(CASE WHEN payment_mode = 'cash' THEN amount ELSE 0 END), 0) AS khata_cash,
				COALESCE(SUM(CASE WHEN payment_mode = 'upi' THEN amount ELSE 0 END), 0) AS khata_upi
			FROM khata_transactions
			WHERE shop_id = $1 AND type = 'RECEIVE_PAYMENT' AND created_at >= $2 AND created_at < $3
		),
		expense_summary AS (
			SELECT
				COALESCE(SUM(CASE WHEN payment_method = 'cash' THEN amount ELSE 0 END), 0) AS cash_exp,
				COALESCE(SUM(amount), 0) AS total_exp
			FROM shop_expenses
			WHERE shop_id = $1 AND expense_date = $4::DATE
		)
		SELECT
			COALESCE(p.cash_sales, 0),
			COALESCE(p.upi_sales, 0),
			COALESCE(p.card_sales, 0),
			COALESCE(p.credit_given, 0),
			COALESCE(p.total_gross_sales, 0),
			COALESCE(p.total_bills_count, 0),
			COALESCE(k.khata_cash, 0),
			COALESCE(k.khata_upi, 0),
			COALESCE(e.cash_exp, 0),
			COALESCE(e.total_exp, 0)
		FROM (SELECT 1) dummy
		LEFT JOIN pos_summary p ON true
		LEFT JOIN khata_summary k ON true
		LEFT JOIN expense_summary e ON true;
	`
	report := &dto.DailyCloseReport{
		Date: dateStr,
	}

	err := r.db.QueryRow(ctx, query, shopID, startOfDay, endOfDay, dateStr).Scan(
		&report.CashSales,
		&report.UPISales,
		&report.CardSales,
		&report.CreditGiven,
		&report.TotalGrossSales,
		&report.TotalBillsCount,
		&report.KhataCashCollected,
		&report.KhataUPICollected,
		&report.CashExpensesPaid,
		&report.TotalExpensesPaid,
	)
	if err != nil {
		r.logger.Error("failed to compute daily close report", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}

	report.TotalKhataCollected = report.KhataCashCollected + report.KhataUPICollected
	report.ExpectedCashInDrawer = report.CashSales + report.KhataCashCollected - report.CashExpensesPaid

	// 1. Fetch itemized sold products sorted by time (newest first), excluding returned quantities
	itemsQuery := `
		SELECT 
			COALESCE(bi.product_name, 'Product'),
			COALESCE(bi.product_sku, ''),
			GREATEST(0, COALESCE(bi.quantity, 1) - COALESCE(bi.returned_quantity, 0))::float8,
			COALESCE(bi.unit_price, 0),
			GREATEST(0, COALESCE(bi.quantity, 1) - COALESCE(bi.returned_quantity, 0)) * COALESCE(bi.unit_price, 0),
			COALESCE(b.payment_method, 'cash'),
			b.created_at
		FROM pos_bill_items bi
		JOIN pos_bills b ON bi.bill_id = b.id
		WHERE b.shop_id = $1 AND b.created_at >= $2 AND b.created_at < $3
		  AND COALESCE(b.status, 'completed') NOT IN ('cancelled', 'returned')
		  AND GREATEST(0, COALESCE(bi.quantity, 1) - COALESCE(bi.returned_quantity, 0)) > 0
		ORDER BY b.created_at DESC
	`
	iRows, err := r.db.Query(ctx, itemsQuery, shopID, startOfDay, endOfDay)
	if err == nil {
		defer iRows.Close()
		var soldItems []dto.DailySoldProductItem
		for iRows.Next() {
			var it dto.DailySoldProductItem
			var soldTime time.Time
			if scanErr := iRows.Scan(&it.ProductName, &it.ProductSKU, &it.Quantity, &it.UnitPrice, &it.TotalPrice, &it.PaymentMode, &soldTime); scanErr == nil {
				it.SoldAt = utils.InUserZone(ctx, soldTime).Format("15:04")
				soldItems = append(soldItems, it)
			}
		}
		report.SoldItems = soldItems
	}

	return report, nil
}

// GetRolling10DayCloseReport aggregates the entire 10-day retention window for comprehensive merchant archiving.
func (r *POSRepo) GetRolling10DayCloseReport(ctx context.Context, shopID string) (*dto.DailyCloseReport, error) {
	query := `
		WITH pos_summary AS (
			SELECT
				COALESCE(SUM(CASE WHEN cash_amount > 0 THEN cash_amount WHEN payment_method = 'cash' THEN total_amount ELSE 0 END), 0) AS cash_sales,
				COALESCE(SUM(CASE WHEN online_amount > 0 THEN online_amount WHEN payment_method IN ('upi', 'online', 'card') THEN total_amount ELSE 0 END), 0) AS upi_sales,
				COALESCE(SUM(CASE WHEN payment_method = 'card' THEN total_amount ELSE 0 END), 0) AS card_sales,
				COALESCE(SUM(CASE WHEN khata_amount > 0 THEN khata_amount WHEN payment_method IN ('credit', 'khata') THEN total_amount ELSE 0 END), 0) AS credit_given,
				COALESCE(SUM(GREATEST(0, total_amount - COALESCE(refunded_amount, 0))), 0) AS total_gross_sales,
				COUNT(*) AS total_bills_count
			FROM pos_bills
			WHERE shop_id = $1 AND created_at >= NOW() - INTERVAL '10 days' AND COALESCE(status, 'completed') != 'cancelled'
		),
		khata_summary AS (
			SELECT
				COALESCE(SUM(CASE WHEN payment_mode = 'cash' THEN amount ELSE 0 END), 0) AS khata_cash,
				COALESCE(SUM(CASE WHEN payment_mode = 'upi' THEN amount ELSE 0 END), 0) AS khata_upi
			FROM khata_transactions
			WHERE shop_id = $1 AND type = 'RECEIVE_PAYMENT' AND created_at >= NOW() - INTERVAL '10 days'
		),
		expense_summary AS (
			SELECT
				COALESCE(SUM(CASE WHEN payment_method = 'cash' THEN amount ELSE 0 END), 0) AS cash_exp,
				COALESCE(SUM(amount), 0) AS total_exp
			FROM shop_expenses
			WHERE shop_id = $1 AND expense_date >= (CURRENT_DATE - INTERVAL '10 days')
		)
		SELECT
			COALESCE(p.cash_sales, 0),
			COALESCE(p.upi_sales, 0),
			COALESCE(p.card_sales, 0),
			COALESCE(p.credit_given, 0),
			COALESCE(p.total_gross_sales, 0),
			COALESCE(p.total_bills_count, 0),
			COALESCE(k.khata_cash, 0),
			COALESCE(k.khata_upi, 0),
			COALESCE(e.cash_exp, 0),
			COALESCE(e.total_exp, 0)
		FROM (SELECT 1) dummy
		LEFT JOIN pos_summary p ON true
		LEFT JOIN khata_summary k ON true
		LEFT JOIN expense_summary e ON true;
	`
	report := &dto.DailyCloseReport{
		Date: "Last 10 Days Rolling Record",
	}

	err := r.db.QueryRow(ctx, query, shopID).Scan(
		&report.CashSales,
		&report.UPISales,
		&report.CardSales,
		&report.CreditGiven,
		&report.TotalGrossSales,
		&report.TotalBillsCount,
		&report.KhataCashCollected,
		&report.KhataUPICollected,
		&report.CashExpensesPaid,
		&report.TotalExpensesPaid,
	)
	if err != nil {
		r.logger.Error("failed to compute 10-day rolling report", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}

	report.TotalKhataCollected = report.KhataCashCollected + report.KhataUPICollected
	report.ExpectedCashInDrawer = report.CashSales + report.KhataCashCollected - report.CashExpensesPaid

	// Fetch all itemized sold products in the last 10 days (newest first)
	itemsQuery := `
		SELECT 
			COALESCE(bi.product_name, 'Product'),
			COALESCE(bi.product_sku, ''),
			COALESCE(bi.quantity, 1)::float8,
			COALESCE(bi.unit_price, 0),
			COALESCE(bi.total_price, 0),
			COALESCE(b.payment_method, 'cash'),
			b.created_at
		FROM pos_bill_items bi
		JOIN pos_bills b ON bi.bill_id = b.id
		WHERE b.shop_id = $1 AND b.created_at >= NOW() - INTERVAL '10 days' AND COALESCE(b.status, 'completed') != 'cancelled'
		ORDER BY b.created_at DESC
	`
	iRows, err := r.db.Query(ctx, itemsQuery, shopID)
	if err == nil {
		defer iRows.Close()
		var soldItems []dto.DailySoldProductItem
		for iRows.Next() {
			var it dto.DailySoldProductItem
			var soldTime time.Time
			if scanErr := iRows.Scan(&it.ProductName, &it.ProductSKU, &it.Quantity, &it.UnitPrice, &it.TotalPrice, &it.PaymentMode, &soldTime); scanErr == nil {
				it.SoldAt = utils.InUserZone(ctx, soldTime).Format("02 Jan 15:04")
				soldItems = append(soldItems, it)
			}
		}
		report.SoldItems = soldItems
	}

	return report, nil
}

// GetMonthlyGSTReport aggregates monthly POS counter sales and calculates slab-wise GST breakdowns.
func (r *POSRepo) GetMonthlyGSTReport(ctx context.Context, shopID string, year, month int, taxRate float64) (*dto.MonthlyGSTReport, error) {
	query := `
		SELECT 
			COUNT(*) AS total_bills,
			COALESCE(SUM(total_amount), 0) AS total_gross_sales,
			COALESCE(SUM(tax_amount), 0) AS total_bill_tax
		FROM pos_bills
		WHERE shop_id = $1
		  AND COALESCE(status, 'completed') != 'cancelled'
		  AND EXTRACT(YEAR FROM created_at) = $2
		  AND EXTRACT(MONTH FROM created_at) = $3
	`
	var totalBills int
	var totalGross, totalBillTax float64
	err := r.db.QueryRow(ctx, query, shopID, year, month).Scan(&totalBills, &totalGross, &totalBillTax)
	if err != nil {
		r.logger.Error("failed to query monthly gst report", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}

	slabQuery := `
		SELECT
			ROUND(COALESCE(bi.gst_rate, 0), 2)::float8 AS rate_pct,
			COALESCE(SUM(bi.total_price), 0)::float8 AS slab_gross,
			COALESCE(SUM(bi.tax_amount), 0)::float8 AS slab_tax
		FROM pos_bill_items bi
		INNER JOIN pos_bills b ON b.id = bi.bill_id
		WHERE b.shop_id = $1
		  AND COALESCE(b.status, 'completed') != 'cancelled'
		  AND EXTRACT(YEAR FROM b.created_at) = $2
		  AND EXTRACT(MONTH FROM b.created_at) = $3
		GROUP BY ROUND(COALESCE(bi.gst_rate, 0), 2)
		ORDER BY rate_pct ASC
	`
	rows, err := r.db.Query(ctx, slabQuery, shopID, year, month)
	var slabs []dto.TaxSlabSummary
	var sumTaxable, sumCGST, sumSGST, sumTax float64

	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var ratePct, slabGross, slabTax float64
			if scanErr := rows.Scan(&ratePct, &slabGross, &slabTax); scanErr != nil {
				continue
			}
			slabTax = math.Round(slabTax*100) / 100
			slabGross = math.Round(slabGross*100) / 100
			slabTaxable := math.Round((slabGross-slabTax)*100) / 100
			if slabTaxable < 0 {
				slabTaxable = 0
			}
			sCGST := math.Round((slabTax/2.0)*100) / 100
			sSGST := math.Round((slabTax-sCGST)*100) / 100

			slabs = append(slabs, dto.TaxSlabSummary{
				TaxRatePct:    ratePct,
				TaxableAmount: slabTaxable,
				CGSTAmount:    sCGST,
				SGSTAmount:    sSGST,
				TotalTax:      slabTax,
				TotalGross:    slabGross,
			})
			sumTaxable += slabTaxable
			sumCGST += sCGST
			sumSGST += sSGST
			sumTax += slabTax
		}
	}

	// Legacy fallback only when no item-level tax records exist yet
	if len(slabs) == 0 || (totalBillTax == 0 && sumTax == 0 && totalGross > 0 && taxRate > 0) {
		if taxRate <= 0 {
			taxRate = 18.0
		}
		sumTaxable = math.Round((totalGross/(1.0+(taxRate/100.0)))*100) / 100
		sumTax = math.Round((totalGross-sumTaxable)*100) / 100
		sumCGST = math.Round((sumTax/2.0)*100) / 100
		sumSGST = math.Round((sumTax-sumCGST)*100) / 100
		slabs = []dto.TaxSlabSummary{
			{
				TaxRatePct:    taxRate,
				TaxableAmount: sumTaxable,
				CGSTAmount:    sumCGST,
				SGSTAmount:    sumSGST,
				TotalTax:      sumTax,
				TotalGross:    totalGross,
			},
		}
	} else {
		sumTaxable = math.Round(sumTaxable*100) / 100
		sumCGST = math.Round(sumCGST*100) / 100
		sumSGST = math.Round(sumSGST*100) / 100
		sumTax = math.Round(sumTax*100) / 100
	}

	monthName := time.Month(month).String()

	return &dto.MonthlyGSTReport{
		ShopID:          shopID,
		Month:           month,
		Year:            year,
		MonthName:       monthName,
		TotalBills:      totalBills,
		TotalGrossSales: totalGross,
		TotalTaxable:    sumTaxable,
		TotalCGST:       sumCGST,
		TotalSGST:       sumSGST,
		TotalTax:        sumTax,
		Slabs:           slabs,
		GeneratedAt:     time.Now().Format(time.RFC3339),
	}, nil
}

// ParkBill saves an active counter cart to pos_parked_bills so the cashier can attend to the next customer.
func (r *POSRepo) ParkBill(ctx context.Context, shopID, label, customerPhone string, cart dto.ParkPOSBillRequest, totalAmount float64) (*model.POSParkedBill, error) {
	cartJSON, err := json.Marshal(cart)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal parked cart: %w", err)
	}

	query := `
		INSERT INTO pos_parked_bills (shop_id, label, customer_phone, cart_data, total_amount, created_at, updated_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, NOW(), NOW())
		ON CONFLICT (shop_id, UPPER(TRIM(label))) WHERE label != ''
		DO UPDATE SET
			customer_phone = EXCLUDED.customer_phone,
			cart_data = EXCLUDED.cart_data,
			total_amount = EXCLUDED.total_amount,
			updated_at = NOW()
		RETURNING id, shop_id, COALESCE(label, ''), COALESCE(customer_phone, ''), total_amount, created_at
	`
	parked := &model.POSParkedBill{}
	err = r.db.QueryRow(ctx, query, shopID, strings.TrimSpace(label), strings.TrimSpace(customerPhone), string(cartJSON), totalAmount).Scan(
		&parked.ID, &parked.ShopID, &parked.Label, &parked.CustomerPhone, &parked.TotalAmount, &parked.CreatedAt,
	)
	if err != nil {
		r.logger.Error("failed to park pos bill", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}
	parked.CartData = cart
	return parked, nil
}

// ListParkedBills returns all active held carts on the shop's counter.
func (r *POSRepo) ListParkedBills(ctx context.Context, shopID string) ([]*dto.ParkedBillSummaryItem, error) {
	query := `
		SELECT id, COALESCE(label, ''), COALESCE(customer_phone, ''), total_amount, created_at,
		       COALESCE(jsonb_array_length(cart_data->'items'), 0) AS items_count
		FROM pos_parked_bills
		WHERE shop_id = $1
		ORDER BY created_at DESC
	`
	rows, err := r.db.Query(ctx, query, shopID)
	if err != nil {
		r.logger.Error("failed to query parked bills", zap.Error(err), zap.String("shop_id", shopID))
		return nil, err
	}
	defer rows.Close()

	var list []*dto.ParkedBillSummaryItem
	for rows.Next() {
		var item dto.ParkedBillSummaryItem
		var createdAt time.Time
		if err := rows.Scan(&item.ID, &item.Label, &item.CustomerPhone, &item.TotalAmount, &createdAt, &item.TotalItems); err != nil {
			return nil, err
		}
		item.ParkedAt = createdAt.Format("02-Jan-2006 15:04:05")
		list = append(list, &item)
	}
	if list == nil {
		list = []*dto.ParkedBillSummaryItem{}
	}
	return list, nil
}

// GetParkedBillByID retrieves a parked bill so it can be restored into the active register.
func (r *POSRepo) GetParkedBillByID(ctx context.Context, shopID, id string) (*dto.ParkedBillDetailResponse, error) {
	query := `
		SELECT id, shop_id, COALESCE(label, ''), COALESCE(customer_phone, ''), cart_data, total_amount, created_at
		FROM pos_parked_bills
		WHERE shop_id = $1 AND (id::text = $2 OR UPPER(TRIM(label)) = UPPER(TRIM($2)))
		LIMIT 1
	`
	var resp dto.ParkedBillDetailResponse
	var cartBytes []byte
	var createdAt time.Time

	err := r.db.QueryRow(ctx, query, shopID, id).Scan(
		&resp.ID, &resp.ShopID, &resp.Label, &resp.CustomerPhone, &cartBytes, &resp.TotalAmount, &createdAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrParkedBillNotFound
		}
		return nil, err
	}

	var cart dto.ParkPOSBillRequest
	if err := json.Unmarshal(cartBytes, &cart); err == nil {
		resp.Items = cart.Items
		resp.DiscountAmount = cart.DiscountAmount
		resp.PaymentMethod = cart.PaymentMethod
	}
	resp.ParkedAt = createdAt.Format("02-Jan-2006 15:04:05")
	return &resp, nil
}

// DeleteParkedBill removes a held cart once completed or discarded.
func (r *POSRepo) DeleteParkedBill(ctx context.Context, shopID, id string) error {
	cmdTag, err := r.db.Exec(ctx, `DELETE FROM pos_parked_bills WHERE shop_id = $1 AND (id::text = $2 OR UPPER(TRIM(label)) = UPPER(TRIM($2)))`, shopID, id)
	if err != nil {
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrParkedBillNotFound
	}
	return nil
}

// GetWeeklyScorecardData computes weekly revenue, growth %, tender breakdown, and net khata cash flow.
func (r *POSRepo) GetWeeklyScorecardData(ctx context.Context, shopID string) (*dto.WeeklyScorecardResponse, error) {
	// Use IST "now" so week boundaries align with the merchant's local calendar (not UTC).
	now := utils.IndianNow()
	currStart := now.AddDate(0, 0, -7)
	prevStart := now.AddDate(0, 0, -14)

	res := &dto.WeeklyScorecardResponse{
		ShopID:            shopID,
		CurrentWeekRange:  fmt.Sprintf("%s - %s", currStart.Format("02 Jan"), now.Format("02 Jan 2006")),
		PreviousWeekRange: fmt.Sprintf("%s - %s", prevStart.Format("02 Jan"), currStart.Format("02 Jan 2006")),
		GeneratedAt:       now.Format("02-Jan-2006 15:04"),
	}

	var wg sync.WaitGroup
	var currErr, prevErr, khataErr, topErr, stockErr error

	wg.Add(5)

	// 1. Current 7 days sales & tender breakdown
	// BUG-FIX: Added COALESCE(status,'completed') != 'cancelled' filter.
	// Previously cancelled bills were counted in weekly revenue, inflating the number.
	go func() {
		defer wg.Done()
		currQuery := `
			SELECT 
				COUNT(*),
				COALESCE(SUM(total_amount), 0),
				COALESCE(SUM(CASE WHEN cash_amount > 0 THEN cash_amount WHEN payment_method = 'cash' THEN total_amount ELSE 0 END), 0),
				COALESCE(SUM(CASE WHEN online_amount > 0 THEN online_amount WHEN payment_method IN ('upi', 'online', 'card') THEN total_amount ELSE 0 END), 0),
				COALESCE(SUM(CASE WHEN khata_amount > 0 THEN khata_amount WHEN payment_method IN ('credit', 'khata') THEN total_amount ELSE 0 END), 0)
			FROM pos_bills
			WHERE shop_id = $1 AND created_at >= $2
			  AND COALESCE(status, 'completed') != 'cancelled'
		`
		currErr = r.db.QueryRow(ctx, currQuery, shopID, currStart).Scan(
			&res.TotalBillsCount,
			&res.CurrentWeekRevenue,
			&res.CashCollected,
			&res.OnlineCollected,
			&res.KhataNewCreditIssued,
		)
		if currErr != nil {
			r.logger.Error("failed to get current week sales", zap.Error(currErr), zap.String("shop_id", shopID))
		} else if res.TotalBillsCount > 0 {
			res.AverageOrderValue = math.Round((res.CurrentWeekRevenue/float64(res.TotalBillsCount))*100) / 100
		}
	}()

	// 2. Previous 7 days revenue for growth %
	// BUG-FIX: Added cancelled filter — previous week was also including voided bills.
	go func() {
		defer wg.Done()
		prevQuery := `
			SELECT COALESCE(SUM(total_amount), 0)
			FROM pos_bills
			WHERE shop_id = $1 AND created_at >= $2 AND created_at < $3
			  AND COALESCE(status, 'completed') != 'cancelled'
		`
		prevErr = r.db.QueryRow(ctx, prevQuery, shopID, prevStart, currStart).Scan(&res.PreviousWeekRevenue)
	}()

	// 3. Khata Cash Recovery for current 7 days
	go func() {
		defer wg.Done()
		khataQuery := `
			SELECT COALESCE(SUM(amount), 0)
			FROM khata_transactions
			WHERE shop_id = $1 AND type = 'RECEIVE_PAYMENT' AND created_at >= $2
		`
		khataErr = r.db.QueryRow(ctx, khataQuery, shopID, currStart).Scan(&res.KhataRecoveredCash)
	}()

	// 4. Top 5 selling products by volume in last 7 days
	// BUG-FIX: Added cancelled filter — cancelled bill items should not count toward bestseller list.
	var topProducts []*dto.WeeklyTopProductItem
	go func() {
		defer wg.Done()
		topQuery := `
			SELECT i.product_id, i.product_name, FLOOR(SUM(i.quantity))::int AS units_sold, SUM(i.total_price) AS total_sales
			FROM pos_bill_items i
			JOIN pos_bills b ON i.bill_id = b.id
			WHERE b.shop_id = $1 AND b.created_at >= $2
			  AND COALESCE(b.status, 'completed') != 'cancelled'
			GROUP BY i.product_id, i.product_name
			ORDER BY units_sold DESC
			LIMIT 5
		`
		rows, err := r.db.Query(ctx, topQuery, shopID, currStart)
		if err != nil {
			topErr = err
			return
		}
		defer rows.Close()

		for rows.Next() {
			var it dto.WeeklyTopProductItem
			if err := rows.Scan(&it.ProductID, &it.ProductName, &it.UnitsSold, &it.TotalSales); err == nil {
				topProducts = append(topProducts, &it)
			}
		}
	}()

	// 5. Critical Out-of-Stock count for items that sold in the last 14 days
	go func() {
		defer wg.Done()
		stockQuery := `
			SELECT COUNT(DISTINCT i.product_id)
			FROM pos_bill_items i
			JOIN pos_bills b ON i.bill_id = b.id
			JOIN inventory inv ON i.product_id = inv.product_id
			WHERE b.shop_id = $1 AND b.created_at >= $2 AND (inv.quantity - inv.reserved_quantity) <= 0
		`
		stockErr = r.db.QueryRow(ctx, stockQuery, shopID, prevStart).Scan(&res.OutOfStockSellersCount)
	}()

	wg.Wait()

	if currErr != nil {
		return nil, currErr
	}
	if prevErr != nil {
		return nil, prevErr
	}
	if khataErr != nil {
		return nil, khataErr
	}
	if topErr != nil {
		return nil, topErr
	}
	if stockErr != nil {
		return nil, stockErr
	}

	if prevErr == nil && res.PreviousWeekRevenue > 0 {
		diff := res.CurrentWeekRevenue - res.PreviousWeekRevenue
		res.GrowthPercentage = math.Round((diff/res.PreviousWeekRevenue)*1000) / 10
	} else if res.CurrentWeekRevenue > 0 {
		res.GrowthPercentage = 100.0
	}

	res.NetKhataCashFlow = res.KhataRecoveredCash - res.KhataNewCreditIssued
	if res.NetKhataCashFlow >= 0 {
		res.KhataHealthStatus = "Healthy Cash Recovery (Collected more udhar than issued)"
	} else {
		res.KhataHealthStatus = "Credit Overextension (Issued more udhar than collected - follow up needed)"
	}

	if topProducts == nil {
		topProducts = []*dto.WeeklyTopProductItem{}
	}
	res.TopSellingProducts = topProducts

	return res, nil
}

// GetCustomerLastBasket fetches the items purchased on the customer's most recent POS bill with live prices.
func (r *POSRepo) GetCustomerLastBasket(ctx context.Context, shopID, customerPhone string) (*dto.CustomerRecentBasketResponse, error) {
	cleanPhone := strings.TrimSpace(customerPhone)
	billQuery := `
		SELECT id, bill_number, created_at
		FROM pos_bills
		WHERE shop_id = $1 AND customer_phone = $2
		ORDER BY created_at DESC
		LIMIT 1
	`
	var billID, billNumber string
	var createdAt time.Time
	err := r.db.QueryRow(ctx, billQuery, shopID, cleanPhone).Scan(&billID, &billNumber, &createdAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errors.New("no previous purchases found for this customer")
		}
		return nil, err
	}

	itemsQuery := `
		SELECT i.product_id, i.product_name, COALESCE(p.sku, ''), FLOOR(i.quantity)::int, i.unit_price, p.price,
		       FLOOR(COALESCE(inv.quantity - inv.reserved_quantity, 0))::int AS available_stock
		FROM pos_bill_items i
		JOIN products p ON i.product_id = p.id
		LEFT JOIN inventory inv ON p.id = inv.product_id
		WHERE i.bill_id = $1
		ORDER BY i.id ASC
	`
	rows, err := r.db.Query(ctx, itemsQuery, billID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var basketItems []*dto.CustomerRecentBasketItem
	var readyCartItems []dto.POSSaleItemRequest
	var estimatedTotal float64

	for rows.Next() {
		var it dto.CustomerRecentBasketItem
		if err := rows.Scan(&it.ProductID, &it.ProductName, &it.SKU, &it.Quantity, &it.LastUnitPrice, &it.CurrentPrice, &it.AvailableStock); err != nil {
			return nil, err
		}
		it.InStock = it.AvailableStock >= it.Quantity
		lineTotal := it.CurrentPrice * float64(it.Quantity)
		estimatedTotal += lineTotal

		basketItems = append(basketItems, &it)
		readyCartItems = append(readyCartItems, dto.POSSaleItemRequest{
			ProductID: it.ProductID,
			Quantity:  float64(it.Quantity),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if basketItems == nil {
		basketItems = []*dto.CustomerRecentBasketItem{}
	}

	return &dto.CustomerRecentBasketResponse{
		CustomerPhone:        cleanPhone,
		LastBillNumber:       billNumber,
		LastBillDate:         createdAt.Format("02-Jan-2006 15:04"),
		TotalItemsCount:      len(basketItems),
		EstimatedTotalAmount: math.Round(estimatedTotal*100) / 100,
		Items:                basketItems,
		ReadyCart: &dto.CreatePOSSaleRequest{
			CustomerPhone: cleanPhone,
			PaymentMethod: "cash",
			Items:         readyCartItems,
		},
	}, nil
}

// ProcessPOSReturnWithTx handles in-store product returns atomically: locks bill, prevents over-returns, restocks inventory, updates bill status, and records return log.
func (r *POSRepo) ProcessPOSReturnWithTx(ctx context.Context, tx pgx.Tx, shopID, returnNumber, creditNoteCode string, req dto.ProcessPOSReturnRequest) (*model.POSBill, float64, int, error) {
	bill, err := r.getBillByNumberWithQuerier(ctx, tx, req.BillNumber, true)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("bill '%s' not found", req.BillNumber)
	}
	if bill.ShopID != shopID {
		return nil, 0, 0, errors.New("bill does not belong to your shop")
	}
	if bill.Status == "cancelled" {
		return nil, 0, 0, errors.New("cannot process return on a cancelled bill")
	}
	if bill.Status == "returned" {
		return nil, 0, 0, errors.New("all items on this bill have already been returned")
	}

	billItemMap := make(map[string]*model.POSBillItem, len(bill.Items))
	for _, it := range bill.Items {
		if it.ProductID != "" {
			billItemMap[it.ProductID] = it
		}
	}

	// Aggregate duplicate product_id entries in the request so quantity caps cannot be bypassed
	aggregatedQty := make(map[string]int, len(req.Items))
	orderedProductIDs := make([]string, 0, len(req.Items))
	for _, retItem := range req.Items {
		if _, seen := aggregatedQty[retItem.ProductID]; !seen {
			orderedProductIDs = append(orderedProductIDs, retItem.ProductID)
		}
		aggregatedQty[retItem.ProductID] += retItem.Quantity
	}

	// Discount pro-ration ratio so discounted bills never refund more than paid
	discountRatio := 1.0
	if bill.Subtotal > 0 && bill.DiscountAmount > 0 {
		discountRatio = bill.TotalAmount / bill.Subtotal
		if discountRatio < 0 {
			discountRatio = 0
		} else if discountRatio > 1 {
			discountRatio = 1
		}
	}

	cleanReason := strings.TrimSpace(req.Reason)
	if cleanReason == "" {
		cleanReason = fmt.Sprintf("Return on Bill %s", req.BillNumber)
	}

	var totalRefund float64
	restockedCount := 0
	maxRemainingRefund := math.Max(0, math.Round((bill.TotalAmount-bill.RefundedAmount)*100)/100)

	const restockQuery = `
		UPDATE inventory
		SET quantity = quantity + $1, updated_at = NOW()
		WHERE product_id = $2
	`
	const markReturnedQuery = `
		UPDATE pos_bill_items
		SET returned_quantity = COALESCE(returned_quantity, 0) + $1
		WHERE id = $2
	`
	const returnInsertQuery = `
		INSERT INTO product_returns (shop_id, user_id, product_id, bill_id, return_number, refund_mode, credit_note_code, quantity, refund_amount, reason, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), $8, $9, $10, NOW())
	`

	batch := &pgx.Batch{}
	for _, productID := range orderedProductIDs {
		retQty := aggregatedQty[productID]
		billedItem, exists := billItemMap[productID]
		if !exists {
			return nil, 0, 0, fmt.Errorf("product %s was not part of bill %s", productID, req.BillNumber)
		}
		remainingReturnable := billedItem.Quantity - billedItem.ReturnedQuantity
		if remainingReturnable <= 0 {
			return nil, 0, 0, fmt.Errorf("'%s' has already been fully returned", billedItem.ProductName)
		}
		if float64(retQty) > remainingReturnable+0.0001 {
			return nil, 0, 0, fmt.Errorf("cannot return quantity %d (only %.3g remaining returnable of %.3g purchased) for '%s'", retQty, remainingReturnable, billedItem.Quantity, billedItem.ProductName)
		}

		itemRefund := math.Round(billedItem.UnitPrice*float64(retQty)*discountRatio*100) / 100
		if totalRefund+itemRefund > maxRemainingRefund {
			itemRefund = math.Max(0, math.Round((maxRemainingRefund-totalRefund)*100)/100)
		}
		totalRefund += itemRefund
		restockedCount += retQty

		batch.Queue(restockQuery, retQty, productID)
		batch.Queue(markReturnedQuery, retQty, billedItem.ID)
		batch.Queue(returnInsertQuery, shopID, bill.CustomerUserID, productID, bill.ID, returnNumber, req.RefundMode, creditNoteCode, retQty, itemRefund, cleanReason)
	}

	br := tx.SendBatch(ctx, batch)
	for range orderedProductIDs {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			r.logger.Error("failed to restock inventory in batch return", zap.Error(err))
			return nil, 0, 0, err
		}
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			r.logger.Error("failed to update pos_bill_items returned_quantity", zap.Error(err))
			return nil, 0, 0, err
		}
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			r.logger.Error("failed to record product return in batch", zap.Error(err))
			return nil, 0, 0, err
		}
	}
	if err := br.Close(); err != nil {
		r.logger.Error("failed to close batch in return", zap.Error(err))
		return nil, 0, 0, err
	}

	totalRefund = math.Round(totalRefund*100) / 100

	// Determine whether all billable items are now fully returned
	allReturned := true
	for _, it := range bill.Items {
		newReturned := it.ReturnedQuantity + float64(aggregatedQty[it.ProductID])
		if newReturned < it.Quantity-0.0001 {
			allReturned = false
			break
		}
	}
	newStatus := "partially_returned"
	if allReturned {
		newStatus = "returned"
	}

	_, err = tx.Exec(
		ctx,
		`UPDATE pos_bills SET refunded_amount = COALESCE(refunded_amount, 0) + $1, status = $2 WHERE id = $3 AND shop_id = $4`,
		totalRefund, newStatus, bill.ID, shopID,
	)
	if err != nil {
		r.logger.Error("failed to update pos_bills status after return", zap.Error(err))
		return nil, 0, 0, err
	}

	return bill, totalRefund, restockedCount, nil
}

func (r *POSRepo) CancelBillWithTx(ctx context.Context, tx pgx.Tx, shopID, billNumber, reason string) (*model.POSBill, error) {
	bill, err := r.getBillByNumberWithQuerier(ctx, tx, billNumber, true)
	if err != nil {
		return nil, fmt.Errorf("bill '%s' not found", billNumber)
	}
	if bill.ShopID != shopID {
		return nil, errors.New("bill does not belong to your shop")
	}
	if bill.Status == "cancelled" {
		return nil, errors.New("bill is already cancelled")
	}

	// 1. State Transition: update status = 'cancelled'
	updateQuery := `
		UPDATE pos_bills
		SET status = 'cancelled', cancellation_reason = $1, cancelled_at = NOW()
		WHERE id = $2 AND shop_id = $3 AND status <> 'cancelled'
	`
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "Cancelled by cashier at counter"
	}

	cmdTag, err := tx.Exec(ctx, updateQuery, cleanReason, bill.ID, shopID)
	if err != nil {
		r.logger.Error("failed to update bill status to cancelled", zap.Error(err), zap.String("bill_number", billNumber))
		return nil, err
	}
	if cmdTag.RowsAffected() == 0 {
		return nil, errors.New("bill is already cancelled")
	}

	// 2. Restock only unreturned catalog items back into inventory
	batch := &pgx.Batch{}
	restockOps := 0
	for _, it := range bill.Items {
		trimmedPID := strings.TrimSpace(it.ProductID)
		if trimmedPID == "" || strings.HasPrefix(trimmedPID, "custom_") {
			continue
		}
		remQty := math.Round((it.Quantity-it.ReturnedQuantity)*1000) / 1000
		if remQty <= 0 {
			continue
		}
		restockQuery := `
			UPDATE inventory
			SET quantity = quantity + $1::numeric(10,3), updated_at = NOW()
			WHERE product_id = $2
		`
		batch.Queue(restockQuery, remQty, trimmedPID)
		restockOps++
	}

	if restockOps > 0 {
		br := tx.SendBatch(ctx, batch)
		defer br.Close()

		for i := 0; i < restockOps; i++ {
			if _, err := br.Exec(); err != nil {
				r.logger.Error("failed to restock inventory on bill cancellation", zap.Error(err))
				return nil, err
			}
		}
	}

	bill.Status = "cancelled"
	return bill, nil
}

// ListBills retrieves paginated POS bills with total sales metrics and items.
func (r *POSRepo) ListBills(ctx context.Context, shopID string, page, limit int, dateFilter string) (*dto.POSBillListResponse, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	offset := (page - 1) * limit

	var whereClause strings.Builder
	whereClause.WriteString("WHERE b.shop_id = $1 AND COALESCE(b.status, 'completed') NOT IN ('cancelled', 'returned') AND GREATEST(0, b.total_amount - COALESCE(b.refunded_amount, 0)) > 0")
	args := []interface{}{shopID}
	argIdx := 2

	startOfToday, endOfToday := utils.IndianDayBounds(time.Now())

	if dateFilter == "today" {
		whereClause.WriteString(fmt.Sprintf(" AND b.created_at >= $%d AND b.created_at < $%d", argIdx, argIdx+1))
		args = append(args, startOfToday, endOfToday)
		argIdx += 2
	} else if dateFilter != "" && dateFilter != "all" {
		if t, err := time.Parse("2006-01-02", dateFilter); err == nil {
			start, end := utils.IndianDayBounds(t)
			whereClause.WriteString(fmt.Sprintf(" AND b.created_at >= $%d AND b.created_at < $%d", argIdx, argIdx+1))
			args = append(args, start, end)
			argIdx += 2
		}
	}

	// Keep historical bills for analytics; do not prune them as part of listing.

	// 1. Get today's total metrics
	var todayBills int
	var todaySales float64
	todayQuery := `
		SELECT COUNT(*), COALESCE(SUM(GREATEST(0, total_amount - COALESCE(refunded_amount, 0))), 0)
		FROM pos_bills
		WHERE shop_id = $1 AND COALESCE(status, 'completed') NOT IN ('cancelled', 'returned') AND GREATEST(0, total_amount - COALESCE(refunded_amount, 0)) > 0 AND created_at >= $2 AND created_at < $3
	`
	if err := r.db.QueryRow(ctx, todayQuery, shopID, startOfToday, endOfToday).Scan(&todayBills, &todaySales); err != nil {
		r.logger.Error("failed to query today's pos sales summary", zap.Error(err))
		return nil, fmt.Errorf("failed to query today's POS sales summary: %w", err)
	}

	// 2. Count total bills matching filter
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM pos_bills b %s", whereClause.String())
	var totalCount int
	err := r.db.QueryRow(ctx, countQuery, args...).Scan(&totalCount)
	if err != nil {
		r.logger.Error("failed to count pos bills", zap.Error(err))
		return nil, err
	}

	// 3. Query bills with items aggregated as JSON
	query := fmt.Sprintf(`
		SELECT 
			b.id,
			b.bill_number,
			COALESCE(b.customer_phone, ''),
			COALESCE(u.full_name, 'Walk-in Customer'),
			b.subtotal,
			b.discount_amount,
			b.total_amount,
			COALESCE(b.refunded_amount, 0),
			b.payment_method,
			COALESCE(b.cash_amount, 0),
			COALESCE(b.online_amount, 0),
			COALESCE(b.khata_amount, 0),
			COALESCE(b.status, 'completed') AS status,
			TO_CHAR(b.created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			COALESCE((SELECT COUNT(*) FROM pos_bill_items bi WHERE bi.bill_id = b.id), 0) AS items_count,
			COALESCE(
				(
					SELECT json_agg(
						json_build_object(
							'id', bi.id,
							'bill_id', bi.bill_id,
							'product_id', COALESCE(bi.product_id::text, ''),
							'product_name', COALESCE(bi.product_name, 'Product'),
							'product_sku', COALESCE(bi.product_sku, ''),
							'quantity', COALESCE(bi.quantity, 1),
							'returned_quantity', COALESCE(bi.returned_quantity, 0),
							'unit_price', COALESCE(bi.unit_price, 0),
							'unit_cost', COALESCE(bi.unit_cost, 0),
							'total_price', COALESCE(bi.total_price, 0)
						)
					)
					FROM pos_bill_items bi
					WHERE bi.bill_id = b.id
				), '[]'::json
			) AS items_json
		FROM pos_bills b
		LEFT JOIN users u ON b.customer_user_id = u.id
		%s
		ORDER BY b.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause.String(), argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		r.logger.Error("failed to list pos bills", zap.Error(err))
		return nil, err
	}
	defer rows.Close()

	bills := make([]*dto.POSBillSummaryItem, 0, limit)
	for rows.Next() {
		item := &dto.POSBillSummaryItem{}
		var itemsJson []byte
		err := rows.Scan(
			&item.ID,
			&item.BillNumber,
			&item.CustomerPhone,
			&item.CustomerName,
			&item.Subtotal,
			&item.DiscountAmount,
			&item.TotalAmount,
			&item.RefundedAmount,
			&item.PaymentMethod,
			&item.CashAmount,
			&item.OnlineAmount,
			&item.KhataAmount,
			&item.Status,
			&item.CreatedAt,
			&item.ItemsCount,
			&itemsJson,
		)
		if err != nil {
			r.logger.Error("failed to scan pos bill summary", zap.Error(err))
			return nil, err
		}

		if len(itemsJson) > 0 {
			var billItems []*model.POSBillItem
			if err := json.Unmarshal(itemsJson, &billItems); err != nil {
				r.logger.Error("failed to decode pos bill items", zap.Error(err), zap.String("bill_number", item.BillNumber))
				return nil, fmt.Errorf("failed to decode items for POS bill %s: %w", item.BillNumber, err)
			}
			item.Items = billItems
		}

		bills = append(bills, item)
	}
	if err := rows.Err(); err != nil {
		r.logger.Error("failed while listing pos bills", zap.Error(err))
		return nil, fmt.Errorf("failed while listing POS bills: %w", err)
	}

	return &dto.POSBillListResponse{
		Bills:      bills,
		TotalCount: totalCount,
		TotalSales: todaySales,
		TodayBills: todayBills,
	}, nil
}
