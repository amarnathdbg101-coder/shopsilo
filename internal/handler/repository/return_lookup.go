// Package repository handles database queries for no-bill reverse return lookups.
package repository

import (
	"context"
	"fmt"
	"strings"

	"shopMe/internal/handler/dto"
	"shopMe/internal/utils"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// ReturnLookupRepo manages reverse transaction lookups for returns without receipt.
type ReturnLookupRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

// NewReturnLookupRepo initializes ReturnLookupRepo.
func NewReturnLookupRepo(db *pgxpool.Pool, logger *zap.Logger) *ReturnLookupRepo {
	return &ReturnLookupRepo{
		db:     db,
		logger: logger,
	}
}

// FindPastPurchases searches past bill items matching product or customer identifiers within a given day window.
func (r *ReturnLookupRepo) FindPastPurchases(ctx context.Context, filter dto.ReturnLookupFilter) ([]*dto.ReturnLookupItem, error) {
	days := filter.Days
	if days <= 0 || days > 180 {
		days = 30 // Default 30 days window for retail returns
	}

	whereClauses := []string{
		"b.shop_id = $1",
		"b.created_at >= NOW() - ($2::int * INTERVAL '1 day')",
		"b.status != 'cancelled'",
	}
	args := []any{filter.ShopID, days}
	argIdx := 3

	if filter.CustomerPhone != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("b.customer_phone = $%d", argIdx))
		args = append(args, filter.CustomerPhone)
		argIdx++
	}

	if filter.BillNumber != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("b.bill_number ILIKE $%d", argIdx))
		args = append(args, "%"+filter.BillNumber+"%")
		argIdx++
	}

	if filter.ProductID != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("bi.product_id = $%d", argIdx))
		args = append(args, filter.ProductID)
		argIdx++
	}

	if filter.Barcode != "" {
		cleanCode := utils.CleanBarcode(filter.Barcode)
		variants := utils.GenerateBarcodeVariants(cleanCode)
		if len(variants) == 0 {
			variants = []string{cleanCode}
		}
		whereClauses = append(whereClauses, fmt.Sprintf("(p.attributes->>'barcode' = ANY($%d) OR p.attributes->>'Barcode' = ANY($%d) OR UPPER(TRIM(COALESCE(p.sku, ''))) = ANY($%d))", argIdx, argIdx, argIdx+1))
		upperVariants := make([]string, 0, len(variants))
		for _, v := range variants {
			upperVariants = append(upperVariants, strings.ToUpper(v))
		}
		args = append(args, variants, upperVariants)
		argIdx += 2
	}

	query := fmt.Sprintf(`
		SELECT b.id, b.bill_number, b.created_at, COALESCE(b.customer_name, ''), COALESCE(b.customer_phone, ''),
		       bi.product_id, bi.variant_id, bi.product_name, FLOOR(bi.quantity)::int, bi.unit_price,
		       COALESCE(bi.unit_cost, 0.00), bi.total_price, b.payment_method, b.status
		FROM pos_bill_items bi
		JOIN pos_bills b ON b.id = bi.bill_id
		LEFT JOIN products p ON p.id = bi.product_id
		WHERE %s
		ORDER BY b.created_at DESC
		LIMIT 50;
	`, strings.Join(whereClauses, " AND "))

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		r.logger.Error("failed to query past purchases for return lookup", zap.Error(err), zap.String("shop_id", filter.ShopID))
		return nil, err
	}
	defer rows.Close()

	results := make([]*dto.ReturnLookupItem, 0)
	for rows.Next() {
		item := &dto.ReturnLookupItem{}
		err := rows.Scan(
			&item.BillID, &item.BillNumber, &item.BilledAt, &item.CustomerName, &item.CustomerPhone,
			&item.ProductID, &item.VariantID, &item.ProductName, &item.QuantitySold, &item.UnitPriceSold,
			&item.UnitCost, &item.TotalPrice, &item.PaymentMethod, &item.BillStatus,
		)
		if err != nil {
			return nil, err
		}
		results = append(results, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}
