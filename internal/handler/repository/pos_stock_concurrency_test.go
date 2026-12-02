package repository_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shopMe/internal/handler/model"
	"shopMe/internal/handler/repository"
	"shopMe/internal/migration"
	"shopMe/internal/utils"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

func connectTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	for _, envPath := range []string{"../../../.env", "../../.env", "../.env", ".env"} {
		if data, err := os.ReadFile(envPath); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "DATABASE_URL=") {
					_ = os.Setenv("DATABASE_URL", strings.TrimPrefix(line, "DATABASE_URL="))
				}
			}
			break
		}
	}

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("Skipping live database test: DATABASE_URL not set")
	}

	pool, err := utils.ConnectDB(dbURL)
	if err != nil {
		t.Skipf("Skipping live database test: unable to connect to db: %v", err)
	}

	if err := migration.RunAutoMigrations(pool); err != nil {
		pool.Close()
		t.Fatalf("failed to run auto migrations: %v", err)
	}

	return pool
}

func setupTestShopAndProduct(t *testing.T, ctx context.Context, pool *pgxpool.Pool, initialQty float64) (string, string, func()) {
	t.Helper()

	var shopID string
	if err := pool.QueryRow(ctx, "SELECT id FROM shops LIMIT 1").Scan(&shopID); err != nil || shopID == "" {
		t.Skip("No shop found in database to run POS concurrency test")
	}

	var productID string
	sku := fmt.Sprintf("CONC-TEST-%d", time.Now().UnixNano())
	slug := strings.ToLower(sku)
	err := pool.QueryRow(ctx, `
		INSERT INTO products (shop_id, name, slug, sku, price, cost_price, base_unit, is_active, created_at, updated_at)
		VALUES ($1, 'Concurrency Test Sugar', $2, $3, 50.00, 40.00, 'kg', true, NOW(), NOW())
		RETURNING id
	`, shopID, slug, sku).Scan(&productID)
	if err != nil {
		t.Fatalf("failed to insert test product: %v", err)
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO inventory (product_id, quantity, reserved_quantity, low_stock_threshold, updated_at)
		VALUES ($1, $2::numeric(10,3), 0, 1, NOW())
	`, productID, initialQty)
	if err != nil {
		_, _ = pool.Exec(ctx, "DELETE FROM products WHERE id = $1", productID)
		t.Fatalf("failed to insert test inventory: %v", err)
	}

	cleanup := func() {
		_, _ = pool.Exec(ctx, "DELETE FROM pos_bills WHERE id IN (SELECT bill_id FROM pos_bill_items WHERE product_id = $1)", productID)
		_, _ = pool.Exec(ctx, "DELETE FROM inventory WHERE product_id = $1", productID)
		_, _ = pool.Exec(ctx, "DELETE FROM products WHERE id = $1", productID)
	}

	return shopID, productID, cleanup
}

func TestCreateSaleWithTx_ZeroOrInsufficientStockBlocked(t *testing.T) {
	pool := connectTestDB(t)
	defer pool.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	shopID, productID, cleanup := setupTestShopAndProduct(t, ctx, pool, 0.300)
	defer cleanup()

	posRepo := repository.NewPOSRepo(pool, zap.NewNop())

	// Attempt to bill 0.500 kg when only 0.300 kg is in stock
	tx, err := posRepo.BeginTx(ctx)
	if err != nil {
		t.Fatalf("BeginTx failed: %v", err)
	}
	defer tx.Rollback(ctx)

	bill := &model.POSBill{
		ShopID:        shopID,
		BillNumber:    fmt.Sprintf("TEST-INSUFF-%d", time.Now().UnixNano()),
		Subtotal:      25.00,
		TotalAmount:   25.00,
		TotalCost:     20.00,
		PaymentMethod: "cash",
		CashAmount:    25.00,
		Items: []*model.POSBillItem{
			{
				ProductID:   productID,
				ProductName: "Concurrency Test Sugar",
				ProductSKU:  "TEST",
				Quantity:    0.500,
				UnitLabel:   "kg",
				UnitPrice:   50.00,
				UnitCost:    40.00,
				TotalPrice:  25.00,
			},
		},
	}

	_, _, _, err = posRepo.CreateSaleWithTx(ctx, tx, bill, 0)
	if !errors.Is(err, repository.ErrInsufficientStock) {
		t.Fatalf("expected ErrInsufficientStock, got: %v", err)
	}
	_ = tx.Rollback(ctx)

	// Verify stock remained untouched at 0.300
	var qty float64
	if err := pool.QueryRow(ctx, "SELECT quantity::float8 FROM inventory WHERE product_id = $1", productID).Scan(&qty); err != nil {
		t.Fatalf("failed to query inventory: %v", err)
	}
	if math.Abs(qty-0.300) > 0.0001 {
		t.Fatalf("expected inventory quantity 0.300, got %.3f", qty)
	}
}

func TestCreateSaleWithTx_FiveDevicesConcurrent100gPrecision(t *testing.T) {
	pool := connectTestDB(t)
	defer pool.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 0.300 kg = 300 grams total stock; 5 devices each try to bill 0.100 kg (100 grams).
	// Exactly 3 must succeed and 2 must fail with ErrInsufficientStock.
	shopID, productID, cleanup := setupTestShopAndProduct(t, ctx, pool, 0.300)
	defer cleanup()

	posRepo := repository.NewPOSRepo(pool, zap.NewNop())

	const devices = 5
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	var successCount int32
	var insuffCount int32
	var otherErrCount int32

	for i := 0; i < devices; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh

			tx, err := posRepo.BeginTx(ctx)
			if err != nil {
				atomic.AddInt32(&otherErrCount, 1)
				return
			}
			defer tx.Rollback(ctx)

			bill := &model.POSBill{
				ShopID:        shopID,
				BillNumber:    fmt.Sprintf("TEST-5DEV-%d-%d", idx, time.Now().UnixNano()),
				Subtotal:      5.00,
				TotalAmount:   5.00,
				TotalCost:     4.00,
				PaymentMethod: "cash",
				CashAmount:    5.00,
				Items: []*model.POSBillItem{
					{
						ProductID:   productID,
						ProductName: "Concurrency Test Sugar",
						ProductSKU:  "TEST",
						Quantity:    0.100,
						UnitLabel:   "kg",
						UnitPrice:   50.00,
						UnitCost:    40.00,
						TotalPrice:  5.00,
					},
				},
			}

			_, _, _, err = posRepo.CreateSaleWithTx(ctx, tx, bill, 0)
			if err != nil {
				if errors.Is(err, repository.ErrInsufficientStock) {
					atomic.AddInt32(&insuffCount, 1)
				} else {
					t.Logf("device %d unexpected error: %v", idx, err)
					atomic.AddInt32(&otherErrCount, 1)
				}
				return
			}

			if err := tx.Commit(ctx); err != nil {
				atomic.AddInt32(&otherErrCount, 1)
				return
			}
			atomic.AddInt32(&successCount, 1)
		}(i)
	}

	close(startCh)
	wg.Wait()

	if otherErrCount != 0 {
		t.Fatalf("expected 0 unexpected errors, got %d", otherErrCount)
	}
	if successCount != 3 {
		t.Fatalf("expected exactly 3 successful bills for 300g stock with 100g each, got %d", successCount)
	}
	if insuffCount != 2 {
		t.Fatalf("expected exactly 2 insufficient stock failures, got %d", insuffCount)
	}

	var finalQty float64
	if err := pool.QueryRow(ctx, "SELECT quantity::float8 FROM inventory WHERE product_id = $1", productID).Scan(&finalQty); err != nil {
		t.Fatalf("failed to query final inventory: %v", err)
	}
	if math.Abs(finalQty) > 0.0001 {
		t.Fatalf("expected final inventory 0.000, got %.3f", finalQty)
	}

	var billCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM pos_bill_items WHERE product_id = $1", productID).Scan(&billCount); err != nil {
		t.Fatalf("failed to count created bill items: %v", err)
	}
	if billCount != 3 {
		t.Fatalf("expected 3 bill items in DB, got %d", billCount)
	}
}

func TestCancelBillWithTx_ConcurrentDoubleCancelPrevented(t *testing.T) {
	pool := connectTestDB(t)
	defer pool.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	shopID, productID, cleanup := setupTestShopAndProduct(t, ctx, pool, 5.000)
	defer cleanup()

	posRepo := repository.NewPOSRepo(pool, zap.NewNop())

	// 1. Create a bill for 2.000 kg (remaining stock becomes 3.000 kg)
	tx, err := posRepo.BeginTx(ctx)
	if err != nil {
		t.Fatalf("BeginTx failed: %v", err)
	}
	billNumber := fmt.Sprintf("TEST-CANCEL-%d", time.Now().UnixNano())
	bill := &model.POSBill{
		ShopID:        shopID,
		BillNumber:    billNumber,
		Subtotal:      100.00,
		TotalAmount:   100.00,
		TotalCost:     80.00,
		PaymentMethod: "cash",
		CashAmount:    100.00,
		Items: []*model.POSBillItem{
			{
				ProductID:   productID,
				ProductName: "Concurrency Test Sugar",
				ProductSKU:  "TEST",
				Quantity:    2.000,
				UnitLabel:   "kg",
				UnitPrice:   50.00,
				UnitCost:    40.00,
				TotalPrice:  100.00,
			},
		},
	}
	if _, _, _, err := posRepo.CreateSaleWithTx(ctx, tx, bill, 0); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("CreateSaleWithTx failed: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	// 2. Two devices try to cancel the same bill concurrently
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	var cancelSuccess int32
	var cancelFail int32

	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startCh

			cTx, err := posRepo.BeginTx(ctx)
			if err != nil {
				atomic.AddInt32(&cancelFail, 1)
				return
			}
			defer cTx.Rollback(ctx)

			if _, err := posRepo.CancelBillWithTx(ctx, cTx, shopID, billNumber, "duplicate test"); err != nil {
				atomic.AddInt32(&cancelFail, 1)
				return
			}
			if err := cTx.Commit(ctx); err != nil {
				atomic.AddInt32(&cancelFail, 1)
				return
			}
			atomic.AddInt32(&cancelSuccess, 1)
		}()
	}

	close(startCh)
	wg.Wait()

	if cancelSuccess != 1 || cancelFail != 1 {
		t.Fatalf("expected 1 cancel success and 1 failure, got success=%d fail=%d", cancelSuccess, cancelFail)
	}

	var finalQty float64
	if err := pool.QueryRow(ctx, "SELECT quantity::float8 FROM inventory WHERE product_id = $1", productID).Scan(&finalQty); err != nil {
		t.Fatalf("failed to query final inventory: %v", err)
	}
	if math.Abs(finalQty-5.000) > 0.0001 {
		t.Fatalf("expected inventory restored to 5.000 (not double-restocked!), got %.3f", finalQty)
	}
}
