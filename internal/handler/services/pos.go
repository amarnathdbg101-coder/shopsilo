// Package services handle business logic.
package services

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"regexp"
	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/model"
	"shopMe/internal/handler/repository"
	"shopMe/internal/reuse"
	"shopMe/internal/utils"
	"strconv"
	"strings"
	"sync"
	"time"
)

type POSService struct {
	posRepo     *repository.POSRepo
	shopRepo    *repository.ShopRepo
	productRepo *repository.ProductRepo
	khataRepo   *repository.KhataRepo
}

func NewPOSService(posRepo *repository.POSRepo, shopRepo *repository.ShopRepo, productRepo *repository.ProductRepo, khataRepo *repository.KhataRepo) *POSService {
	return &POSService{
		posRepo:     posRepo,
		shopRepo:    shopRepo,
		productRepo: productRepo,
		khataRepo:   khataRepo,
	}
}

func generateBillNumber() string {
	n, err := rand.Int(rand.Reader, big.NewInt(9000))
	randPart := int64(1000)
	if err == nil {
		randPart = n.Int64() + 1000
	}
	return fmt.Sprintf("BIL-%s-%04d", time.Now().Format("060102"), randPart)
}

func validatePOSItems(items []dto.POSSaleItemRequest) error {
	_, err := normalizePOSItems(items)
	return err
}

func normalizePOSItems(items []dto.POSSaleItemRequest) ([]dto.POSSaleItemRequest, error) {
	if len(items) == 0 {
		return nil, errors.New("at least one item is required to create a bill")
	}

	normalized := make([]dto.POSSaleItemRequest, 0, len(items))
	seen := make(map[string]int, len(items))

	for _, it := range items {
		cleanPID := strings.TrimSpace(it.ProductID)
		cleanName := strings.TrimSpace(it.Name)
		if cleanPID == "" && cleanName == "" {
			return nil, errors.New("product id or item name is required for every bill item")
		}
		if it.Quantity <= 0 {
			return nil, errors.New("item quantity must be greater than zero")
		}
		if it.CustomPrice != nil && *it.CustomPrice < 0 {
			return nil, errors.New("custom price cannot be negative")
		}

		key := cleanPID
		if key == "" || strings.HasPrefix(key, "custom_") {
			key = "custom:" + cleanName
		} else if it.UnitMode == "pack" {
			key = cleanPID + ":pack"
		}

		if idx, exists := seen[key]; exists {
			current := &normalized[idx]
			if current.CustomPrice != nil && it.CustomPrice != nil && *current.CustomPrice != *it.CustomPrice {
				return nil, fmt.Errorf("conflicting custom prices for item '%s' in the same cart", cleanName)
			}
			if it.CustomPrice != nil {
				current.CustomPrice = it.CustomPrice
			}
			current.Quantity += it.Quantity
			continue
		}

		normalized = append(normalized, it)
		seen[key] = len(normalized) - 1
	}

	return normalized, nil
}

func calculateParkedCartTotal(items []dto.POSSaleItemRequest, products map[string]*model.Product) (float64, error) {
	if len(items) == 0 {
		return 0, errors.New("cannot park an empty cart")
	}

	totalAmount := 0.0
	for _, it := range items {
		if strings.TrimSpace(it.ProductID) == "" {
			return 0, errors.New("product id is required for every parked item")
		}
		if it.Quantity <= 0 {
			return 0, errors.New("item quantity must be greater than zero")
		}

		if it.CustomPrice != nil {
			if *it.CustomPrice < 0 {
				return 0, errors.New("custom price cannot be negative")
			}
			totalAmount += *it.CustomPrice * it.Quantity
			continue
		}

		prod, ok := products[it.ProductID]
		if !ok || prod == nil {
			return 0, fmt.Errorf("product %s not found or inactive in your shop", it.ProductID)
		}
		totalAmount += prod.Price * it.Quantity
	}

	return totalAmount, nil
}

// CreateSaleSaga coordinates order checkout using distributed saga orchestration with automatic reverse compensation on failure.
func (s *POSService) CreateSaleSaga(ctx context.Context, shopOwnerUserID string, input dto.CreatePOSSaleRequest) (*dto.POSSaleResponse, error) {
	orchestrator := NewOrderSagaOrchestrator(s.posRepo, s.shopRepo, s.productRepo, s.khataRepo, nil)
	result, err := orchestrator.Execute(ctx, OrderCheckoutSagaInput{
		ShopOwnerUserID:     shopOwnerUserID,
		CustomerPhone:       input.CustomerPhone,
		CustomerName:        input.CustomerName,
		PaymentMethod:       input.PaymentMethod,
		Items:               input.Items,
		SplitPayments:       input.SplitPayments,
		DiscountAmount:      input.DiscountAmount,
		RedeemLoyaltyPoints: input.RedeemLoyaltyPoints,
	})
	if err != nil {
		return nil, err
	}
	return result.SaleResponse, nil
}

// CreateSale creates a fast walk-in counter sale, deducts stock, credits loyalty points, and generates bill.
func (s *POSService) CreateSale(ctx context.Context, shopOwnerUserID string, input dto.CreatePOSSaleRequest) (*dto.POSSaleResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	// 1. Idempotency Guard: return existing bill if the same idempotency_key was already processed
	cleanIdempKey := strings.TrimSpace(input.IdempotencyKey)
	if cleanIdempKey != "" {
		if existingBill, err := s.posRepo.FindBillByIdempotencyKey(ctx, shop.ID, cleanIdempKey); err == nil && existingBill != nil {
			receiptURL := fmt.Sprintf("/shops/me/pos/receipts/%s.pdf", existingBill.BillNumber)
			return &dto.POSSaleResponse{
				Bill:              existingBill,
				ReceiptURL:        receiptURL,
				UPIQRPayload:      buildUPIQRPayload(shop.UPIID, shop.Name, existingBill.BillNumber, existingBill.TotalAmount),
				CreditNoteApplied: existingBill.CreditNoteAmount,
				TotalSavings:      existingBill.TotalSavings,
				IdempotentHit:     true,
				WhatsAppShareURL:  buildWhatsAppBillURL(existingBill.CustomerPhone, shop.Name, shop.Slug, existingBill.BillNumber, existingBill.TotalAmount, existingBill.TotalSavings, receiptURL),
			}, nil
		}
	}

	if input.PaymentMethod == "credit" && strings.TrimSpace(input.CustomerPhone) == "" {
		return nil, errors.New("customer phone number is required when billing on credit (udhar)")
	}

	normalizedItems, err := normalizePOSItems(input.Items)
	if err != nil {
		return nil, err
	}
	input.Items = normalizedItems

	var billItems []*model.POSBillItem
	var subtotal float64
	var totalCost float64
	var totalTax float64
	var totalSavings float64

	// Fetch catalog products in a single optimized batch query
	catalogProductIDs := make([]string, 0, len(input.Items))
	for _, it := range input.Items {
		pid := strings.TrimSpace(it.ProductID)
		if pid != "" && !strings.HasPrefix(pid, "custom_") {
			catalogProductIDs = append(catalogProductIDs, pid)
		}
	}

	var prodsMap map[string]*model.Product
	if len(catalogProductIDs) > 0 {
		var err error
		prodsMap, err = s.productRepo.FindByIDs(ctx, shop.ID, catalogProductIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch products: %w", err)
		}
	} else {
		prodsMap = make(map[string]*model.Product)
	}

	// Process each item (Catalog product OR Loose/Custom item)
	for _, it := range input.Items {
		pid := strings.TrimSpace(it.ProductID)
		isCustom := pid == "" || strings.HasPrefix(pid, "custom_")

		var itemName string
		var itemSKU string
		var unitPrice float64
		var unitCost float64
		var validProductID string
		deductQty := it.Quantity
		unitLabel := "pcs"
		var gstRate float64
		var hsnCode string
		isTaxInclusive := true
		var mrpPrice float64
		var trackExpiry bool

		if isCustom {
			itemName = strings.TrimSpace(it.Name)
			if itemName == "" {
				itemName = "Custom Item"
			}
			itemSKU = "CUSTOM"
			if it.CustomPrice != nil && *it.CustomPrice >= 0 {
				unitPrice = *it.CustomPrice
			} else if it.UnitPrice > 0 {
				unitPrice = it.UnitPrice
			} else {
				return nil, errors.New("price required for custom/loose item")
			}
			unitCost = 0
			validProductID = ""
		} else {
			prod, exists := prodsMap[pid]
			if !exists || prod == nil {
				return nil, fmt.Errorf("product %s not found or inactive in your shop", pid)
			}
			validProductID = prod.ID
			itemName = prod.Name
			itemSKU = prod.SKU
			unitPrice = prod.Price
			unitCost = prod.CostPrice
			gstRate = prod.GSTRate
			hsnCode = prod.HSNCode
			isTaxInclusive = prod.IsTaxInclusive
			mrpPrice = prod.ComparePrice
			trackExpiry = prod.TrackExpiry
			if strings.TrimSpace(prod.BaseUnit) != "" {
				unitLabel = strings.TrimSpace(prod.BaseUnit)
			}

			// Multi-unit pack billing (e.g., selling 2 Peti when 1 Peti = 12 pcs)
			if it.UnitMode == "pack" && prod.PackSize > 0 {
				deductQty = math.Round((it.Quantity*prod.PackSize)*1000) / 1000
				if prod.PackPrice > 0 {
					unitPrice = math.Round((prod.PackPrice/prod.PackSize)*100) / 100
				}
				if strings.TrimSpace(prod.PackUnit) != "" {
					itemName = fmt.Sprintf("%s (%g %s)", prod.Name, it.Quantity, prod.PackUnit)
				}
			}

			if it.CustomPrice != nil {
				if *it.CustomPrice < 0 {
					return nil, errors.New("custom price cannot be negative")
				}
				unitPrice = *it.CustomPrice
			}

			// Strict Loss Prevention Guardrail
			if prod.CostPrice > 0 && unitPrice < prod.CostPrice {
				lossPerUnit := prod.CostPrice - unitPrice
				return nil, fmt.Errorf("loss prevention alert: cannot sell '%s' at Rs.%.2f below wholesale cost of Rs.%.2f (loss of Rs.%.2f per unit); bill generation blocked", prod.Name, unitPrice, prod.CostPrice, lossPerUnit)
			}
		}

		lineTotal := math.Round((unitPrice*deductQty)*100) / 100
		lineCost := math.Round((unitCost*deductQty)*100) / 100

		// Item-wise GST calculation (skipped only for 'composition' dealers who cannot charge tax on bills)
		var itemTax float64
		if !strings.EqualFold(shop.GSTMode, "composition") && gstRate > 0 {
			if isTaxInclusive {
				itemTax = math.Round((lineTotal-(lineTotal/(1.0+(gstRate/100.0))))*100) / 100
			} else {
				itemTax = math.Round((lineTotal*(gstRate/100.0))*100) / 100
				lineTotal = math.Round((lineTotal+itemTax)*100) / 100
			}
		}

		// MRP vs Selling Price savings ("You Saved Rs.X")
		var itemSavings float64
		if mrpPrice > unitPrice {
			itemSavings = math.Round(((mrpPrice-unitPrice)*deductQty)*100) / 100
		}

		subtotal += lineTotal
		totalCost += lineCost
		totalTax += itemTax
		totalSavings += itemSavings

		billItems = append(billItems, &model.POSBillItem{
			ProductID:   validProductID,
			ProductName: itemName,
			ProductSKU:  itemSKU,
			Quantity:    deductQty,
			UnitLabel:   unitLabel,
			UnitPrice:   unitPrice,
			UnitCost:    unitCost,
			GSTRate:     gstRate,
			HSNCode:     hsnCode,
			TaxAmount:   itemTax,
			MRPSavings:  itemSavings,
			TotalPrice:  lineTotal,
			TrackExpiry: trackExpiry,
		})
	}

	subtotal = math.Round(subtotal*100) / 100
	totalCost = math.Round(totalCost*100) / 100
	totalTax = math.Round(totalTax*100) / 100
	cgstAmount := math.Round((totalTax/2.0)*100) / 100
	sgstAmount := math.Round((totalTax-cgstAmount)*100) / 100
	totalSavings = math.Round(totalSavings*100) / 100

	discount := input.DiscountAmount
	if discount < 0 {
		discount = 0
	}

	// Loyalty points redemption discount (1 point = Rs. 0.50 discount)
	var loyaltyDiscount float64
	if input.RedeemLoyaltyPoints > 0 {
		loyaltyDiscount = math.Round(float64(input.RedeemLoyaltyPoints)*0.50*100) / 100
		discount += loyaltyDiscount
	}
	if discount > subtotal {
		discount = subtotal
	}
	discount = math.Round(discount*100) / 100

	totalAmount := math.Round((subtotal-discount)*100) / 100
	if totalAmount < 0 {
		totalAmount = 0
	}

	tx, err := s.posRepo.BeginTx(ctx)
	if err != nil {
		return nil, errors.New("failed to begin transaction")
	}
	defer tx.Rollback(ctx)

	// Redeem Store Credit Note inside the transaction if provided
	cleanCreditCode := strings.TrimSpace(input.CreditNoteCode)
	var creditApplied float64
	if cleanCreditCode != "" && totalAmount > 0 {
		creditApplied, err = s.posRepo.RedeemCreditNoteWithTx(ctx, tx, shop.ID, cleanCreditCode, totalAmount, "")
		if err != nil {
			return nil, err
		}
		totalAmount = math.Round((totalAmount-creditApplied)*100) / 100
		if totalAmount < 0 {
			totalAmount = 0
		}
	}

	// Multi-Tender Split Calculation (after discount & credit note deduction)
	var cashAmount, onlineAmount, khataAmount float64
	cleanPhone := strings.TrimSpace(input.CustomerPhone)
	custName := strings.TrimSpace(input.CustomerName)
	if custName == "" {
		custName = "Walk-in Customer"
	}

	switch input.PaymentMethod {
	case "split":
		if input.SplitPayments == nil {
			return nil, errors.New("split_payments details required when payment method is split")
		}
		cashAmount = input.SplitPayments.CashAmount
		onlineAmount = input.SplitPayments.OnlineAmount
		khataAmount = input.SplitPayments.KhataAmount
		if cashAmount < 0 || onlineAmount < 0 || khataAmount < 0 {
			return nil, errors.New("split payment amounts cannot be negative")
		}

		splitSum := cashAmount + onlineAmount + khataAmount
		if math.Abs(splitSum-totalAmount) > 0.05 {
			return nil, fmt.Errorf("split payment sum (Rs.%.2f) does not match total bill amount (Rs.%.2f)", splitSum, totalAmount)
		}
		if khataAmount > 0 && cleanPhone == "" {
			return nil, errors.New("customer phone number is required when splitting with khata (udhar)")
		}
	case "cash":
		cashAmount = totalAmount
	case "credit", "khata":
		if cleanPhone == "" {
			return nil, errors.New("customer phone number is required when billing on credit (udhar)")
		}
		khataAmount = totalAmount
	default:
		// upi, online, card
		onlineAmount = totalAmount
	}

	bill := &model.POSBill{
		ShopID:           shop.ID,
		BillNumber:       generateBillNumber(),
		IdempotencyKey:   cleanIdempKey,
		CustomerPhone:    cleanPhone,
		Subtotal:         subtotal,
		DiscountAmount:   discount,
		TaxAmount:        totalTax,
		CGSTAmount:       cgstAmount,
		SGSTAmount:       sgstAmount,
		CreditNoteCode:   cleanCreditCode,
		CreditNoteAmount: creditApplied,
		TotalSavings:     totalSavings,
		TotalAmount:      totalAmount,
		TotalCost:        totalCost,
		PaymentMethod:    input.PaymentMethod,
		CashAmount:       cashAmount,
		OnlineAmount:     onlineAmount,
		KhataAmount:      khataAmount,
		Items:            billItems,
		Shop:             shop,
	}

	createdBill, pointsAwarded, pointsRedeemed, err := s.posRepo.CreateSaleWithTx(ctx, tx, bill, input.RedeemLoyaltyPoints)
	if err != nil {
		return nil, err
	}

	// Link redeemed credit note to the newly created bill ID
	if creditApplied > 0 && cleanCreditCode != "" {
		_, _ = tx.Exec(ctx,
			`UPDATE product_returns SET redeemed_bill_id = $1 WHERE shop_id = $2 AND UPPER(TRIM(credit_note_code)) = UPPER($3)`,
			createdBill.ID, shop.ID, cleanCreditCode,
		)
	}

	// Atomically record customer khata debt INSIDE the transaction if khata (udhar) was used
	if khataAmount > 0 && s.khataRepo != nil {
		var itmSummary string
		if len(createdBill.Items) > 0 {
			var names []string
			for _, item := range createdBill.Items {
				names = append(names, fmt.Sprintf("%.3gx %s", item.Quantity, item.ProductName))
				if len(names) >= 4 {
					break
				}
			}
			itmSummary = fmt.Sprintf("%d items: %s", len(createdBill.Items), strings.Join(names, ", "))
		}
		receiptURL := fmt.Sprintf("/shops/me/pos/receipts/%s.pdf", createdBill.BillNumber)
		_, err := s.khataRepo.RecordTransactionWithTx(
			ctx,
			tx,
			shop.ID,
			createdBill.CustomerPhone,
			custName,
			model.KhataTxTypeGiveCredit,
			khataAmount,
			fmt.Sprintf("POS Bill %s", createdBill.BillNumber),
			createdBill.BillNumber,
			"",
			receiptURL,
			itmSummary,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to record khata udhar transaction: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("failed to commit sale transaction")
	}

	go func(sID, sSlug string, b *model.POSBill, kAmt float64) {
		InvalidateAnalyticsCache(sID)

		wsHub := GetWebSocketHub(nil)
		wsHub.BroadcastToShop(sID, "POS_SALE_COMPLETED", map[string]interface{}{
			"shop_id":        sID,
			"bill_number":    b.BillNumber,
			"total_amount":   b.TotalAmount,
			"payment_method": b.PaymentMethod,
			"customer_phone": b.CustomerPhone,
			"bill":           b,
		})
		if kAmt > 0 {
			wsHub.BroadcastToShop(sID, "KHATA_MUTATED", map[string]interface{}{
				"customer_phone": b.CustomerPhone,
				"delta":          kAmt,
			})
		}
		for _, itm := range b.Items {
			if !strings.HasPrefix(itm.ProductID, "custom_") && itm.ProductID != "" {
				wsHub.BroadcastToShopAndStorefront(sID, sSlug, "STOCK_CHANGED", map[string]interface{}{
					"product_id": itm.ProductID,
					"shop_id":    sID,
					"stock":      itm.RemainingStock,
				})
			}
		}
	}(shop.ID, shop.Slug, createdBill, khataAmount)

	receiptURL := fmt.Sprintf("/shops/me/pos/receipts/%s.pdf", createdBill.BillNumber)
	whatsAppShareURL := buildWhatsAppBillURL(createdBill.CustomerPhone, shop.Name, shop.Slug, createdBill.BillNumber, createdBill.TotalAmount, totalSavings, receiptURL)
	upiQRPayload := buildUPIQRPayload(shop.UPIID, shop.Name, createdBill.BillNumber, createdBill.TotalAmount)

	return &dto.POSSaleResponse{
		Bill:                  createdBill,
		ReceiptURL:            receiptURL,
		UPIQRPayload:          upiQRPayload,
		CreditNoteApplied:     creditApplied,
		TotalSavings:          totalSavings,
		LoyaltyPointsCredited: pointsAwarded,
		LoyaltyPointsRedeemed: pointsRedeemed,
		LoyaltyDiscountAmount: loyaltyDiscount,
		WhatsAppShareURL:      whatsAppShareURL,
	}, nil
}

func (s *POSService) CancelPOSBill(ctx context.Context, shopOwnerUserID, billNumber, reason string) (*model.POSBill, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	tx, err := s.posRepo.BeginTx(ctx)
	if err != nil {
		return nil, errors.New("failed to start database transaction")
	}
	defer tx.Rollback(ctx)

	bill, err := s.posRepo.CancelBillWithTx(ctx, tx, shop.ID, billNumber, reason)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("failed to commit bill cancellation transaction")
	}

	InvalidateAnalyticsCache(shop.ID)

	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToShop(shop.ID, "POS_BILL_CANCELLED", map[string]interface{}{
		"shop_id":     shop.ID,
		"bill_number": billNumber,
		"bill":        bill,
	})
	if bill != nil && (strings.EqualFold(bill.PaymentMethod, "khata") ||
		strings.EqualFold(bill.PaymentMethod, "credit") ||
		strings.EqualFold(bill.PaymentMethod, "udhar") ||
		strings.EqualFold(bill.PaymentMethod, "split")) {
		wsHub.BroadcastToShop(shop.ID, "KHATA_MUTATED", map[string]interface{}{
			"shop_id":     shop.ID,
			"bill_number": billNumber,
		})
	}

	return bill, nil
}

// buildUPIQRPayload creates a 0%-commission NPCI UPI deep-link payload for counter QR display.
func buildUPIQRPayload(upiID, shopName, billNumber string, amount float64) string {
	cleanUPI := strings.TrimSpace(upiID)
	if cleanUPI == "" || amount <= 0 {
		return ""
	}
	return fmt.Sprintf(
		"upi://pay?pa=%s&pn=%s&am=%.2f&cu=INR&tn=%s",
		url.QueryEscape(cleanUPI),
		url.QueryEscape(strings.TrimSpace(shopName)),
		amount,
		url.QueryEscape("Bill-"+billNumber),
	)
}

// buildWhatsAppBillURL creates a clickable WhatsApp Click-to-Chat URL for sending the bill receipt and storefront link.
func buildWhatsAppBillURL(customerPhone, shopName, shopSlug, billNumber string, totalAmount, totalSavings float64, receiptURL string) string {
	var digits strings.Builder
	for _, r := range customerPhone {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	phone := digits.String()
	if len(phone) == 10 {
		phone = "91" + phone
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf(
		"Namaste! Thank you for shopping at %s. Your bill #%s for Rs.%.2f is ready.",
		shopName, billNumber, totalAmount,
	))
	if totalSavings > 0 {
		sb.WriteString(fmt.Sprintf(" Aapne is bill par Rs.%.2f bachaye!", totalSavings))
	}
	sb.WriteString(fmt.Sprintf(" Receipt: %s", receiptURL))
	if cleanSlug := strings.TrimSpace(shopSlug); cleanSlug != "" {
		sb.WriteString(fmt.Sprintf(" | Order again online: https://shopsilo.in/shop/%s", cleanSlug))
	}
	msg := sb.String()

	if phone == "" {
		return fmt.Sprintf("https://api.whatsapp.com/send?text=%s", url.QueryEscape(msg))
	}
	return fmt.Sprintf("https://wa.me/%s?text=%s", phone, url.QueryEscape(msg))
}

// ScanBarcode enables counter barcode scanners to instantly identify an item and check available stock.
func (s *POSService) ScanBarcode(ctx context.Context, shopOwnerUserID, sku string) (*dto.BarcodeScanResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	trimmedSKU := utils.CleanBarcode(sku)
	if trimmedSKU == "" {
		return nil, errors.New("barcode / SKU is required")
	}

	prod, err := s.productRepo.FindBySKU(ctx, shop.ID, trimmedSKU)
	if err != nil {
		if errors.Is(err, repository.ErrProductNotFound) {
			return nil, errors.New("product not found with this barcode")
		}
		return nil, err
	}

	availQty := 0
	if prod.Inventory != nil {
		availQty = prod.Inventory.AvailableQuantity
	}

	return &dto.BarcodeScanResponse{
		ProductID:         prod.ID,
		ShopID:            prod.ShopID,
		Name:              prod.Name,
		SKU:               prod.SKU,
		Price:             prod.Price,
		Images:            prod.Images,
		AvailableQuantity: availQty,
		IsActive:          prod.IsActive,
	}, nil
}

// GetBillShareLink generates a WhatsApp click-to-chat link for any existing POS bill.
func (s *POSService) GetBillShareLink(ctx context.Context, shopOwnerUserID, billNumber string) (*dto.POSBillShareResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	bill, err := s.posRepo.GetBillByNumber(ctx, strings.TrimSpace(billNumber))
	if err != nil {
		return nil, err
	}
	if bill.ShopID != shop.ID {
		return nil, errors.New("bill belongs to another shop")
	}

	receiptURL := fmt.Sprintf("/shops/me/pos/receipts/%s.pdf", bill.BillNumber)
	shareURL := buildWhatsAppBillURL(bill.CustomerPhone, shop.Name, shop.Slug, bill.BillNumber, bill.TotalAmount, bill.TotalSavings, receiptURL)

	return &dto.POSBillShareResponse{
		BillNumber:       bill.BillNumber,
		CustomerPhone:    bill.CustomerPhone,
		MaskedPhone:      reuse.MaskPhoneNumber(bill.CustomerPhone),
		TotalAmount:      bill.TotalAmount,
		ReceiptURL:       receiptURL,
		WhatsAppShareURL: shareURL,
	}, nil
}

// GetDailySummary returns today's counter cash and UPI register numbers.
func (s *POSService) GetDailySummary(ctx context.Context, shopOwnerUserID string) (*model.DailySalesSummary, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	return s.posRepo.GetDailySummary(ctx, shop.ID, utils.NowInContext(ctx))
}

// GenerateReceiptPDF generates the PDF bytes for a digital bill receipt with concurrency limiting.
func (s *POSService) GenerateReceiptPDF(ctx context.Context, billNumber string) ([]byte, error) {
	cacheKey := "receipt_pdf:" + billNumber
	if cachedBytes, found := utils.GetCachedPDF(cacheKey); found {
		return cachedBytes, nil
	}

	bill, err := s.posRepo.GetBillByNumber(ctx, billNumber)
	if err != nil {
		if errors.Is(err, repository.ErrBillNotFound) {
			return nil, repository.ErrBillNotFound
		}
		return nil, err
	}

	pdfBytes, err := utils.RenderPDFWithConcurrencyLimit(ctx, func() ([]byte, error) {
		return utils.GenerateSmartBillPDF(ctx, bill)
	})
	if err != nil {
		return nil, err
	}
	utils.SetCachedPDF(cacheKey, pdfBytes, 24*time.Hour)
	return pdfBytes, nil
}

// GetDailyCloseReport aggregates end-of-day counter sales, khata debt repayments, and expenses to calculate physical drawer cash.
func (s *POSService) GetDailyCloseReport(ctx context.Context, shopOwnerUserID, dateStr string) (*dto.DailyCloseReport, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	targetDate := utils.NowInContext(ctx)
	if strings.TrimSpace(dateStr) != "" {
		if t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(dateStr), utils.LocationFromContext(ctx)); err == nil {
			targetDate = t
		}
	}

	return s.posRepo.GetDailyCloseReport(ctx, shop.ID, targetDate)
}

// GetMonthlyGSTReport calculates monthly turnover, GST tax liability, and generates a formatted message for the merchant's CA.
func (s *POSService) GetMonthlyGSTReport(ctx context.Context, shopOwnerUserID string, year, month int, taxRate float64) (*dto.MonthlyGSTReport, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	now := utils.NowInContext(ctx)
	if year <= 0 {
		year = now.Year()
	}
	if month <= 0 || month > 12 {
		month = int(now.Month())
	}
	if taxRate <= 0 {
		taxRate = 18.0
	}

	report, err := s.posRepo.GetMonthlyGSTReport(ctx, shop.ID, year, month, taxRate)
	if err != nil {
		return nil, err
	}

	report.ShopName = shop.Name

	// Generate ready-to-share WhatsApp copy for the Chartered Accountant
	var slabLines strings.Builder
	for _, sl := range report.Slabs {
		slabLines.WriteString(fmt.Sprintf("\n  • %.0f%% GST: Taxable Rs. %.2f | CGST Rs. %.2f | SGST Rs. %.2f", sl.TaxRatePct, sl.TaxableAmount, sl.CGSTAmount, sl.SGSTAmount))
	}
	caText := fmt.Sprintf(
		"Dear CA Sir, Here is the GST Sales Summary for %s (%s %d):\n- Total Invoices: %d\n- Gross Turnover: Rs. %.2f\n- Taxable Amount: Rs. %.2f\n- Total CGST: Rs. %.2f\n- Total SGST: Rs. %.2f\n- Total GST: Rs. %.2f%s\nGenerated via ShopMe POS.",
		shop.Name, report.MonthName, report.Year, report.TotalBills, report.TotalGrossSales,
		report.TotalTaxable, report.TotalCGST, report.TotalSGST, report.TotalTax, slabLines.String(),
	)
	report.SummaryTextForCA = caText
	report.WhatsAppShareURL = fmt.Sprintf("https://wa.me/?text=%s", url.QueryEscape(caText))

	return report, nil
}

// ParkBill pauses an active counter cart so the cashier can bill other customers.
func (s *POSService) ParkBill(ctx context.Context, shopOwnerUserID string, input dto.ParkPOSBillRequest) (*model.POSParkedBill, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	normalizedItems, err := normalizePOSItems(input.Items)
	if err != nil {
		return nil, err
	}
	input.Items = normalizedItems

	productIDs := make([]string, 0, len(input.Items))
	for _, it := range input.Items {
		productIDs = append(productIDs, it.ProductID)
	}

	productsMap, err := s.productRepo.FindByIDs(ctx, shop.ID, productIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch products for parked cart: %w", err)
	}

	totalAmount, err := calculateParkedCartTotal(input.Items, productsMap)
	if err != nil {
		return nil, err
	}
	if totalAmount < input.DiscountAmount {
		totalAmount = 0
	} else {
		totalAmount -= input.DiscountAmount
	}

	label := strings.TrimSpace(input.Label)
	if label == "" {
		label = fmt.Sprintf("Parked Cart (%s)", time.Now().Format("15:04"))
	}

	parked, err := s.posRepo.ParkBill(ctx, shop.ID, label, input.CustomerPhone, input, totalAmount)
	if err != nil {
		return nil, err
	}

	// Real-Time WebSocket broadcast to all connected devices in the shop
	wsHub := GetWebSocketHub(nil)
	if wsHub != nil {
		wsHub.BroadcastToShop(shop.ID, "POS_PARKED_BILLS_CHANGED", map[string]interface{}{
			"id":             parked.ID,
			"shop_id":        parked.ShopID,
			"label":          parked.Label,
			"customer_phone": parked.CustomerPhone,
			"total_amount":   parked.TotalAmount,
			"items_count":    len(input.Items),
			"parked_at":      parked.CreatedAt.Format("02-Jan-2006 15:04:05"),
		})
	}

	return parked, nil
}

// ListParkedBills returns all carts currently on hold.
func (s *POSService) ListParkedBills(ctx context.Context, shopOwnerUserID string) ([]*dto.ParkedBillSummaryItem, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	items, err := s.posRepo.ListParkedBills(ctx, shop.ID)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		it.MaskedPhone = reuse.MaskPhoneNumber(it.CustomerPhone)
	}
	return items, nil
}

// GetParkedBill retrieves a held cart to restore onto the register.
func (s *POSService) GetParkedBill(ctx context.Context, shopOwnerUserID, id string) (*dto.ParkedBillDetailResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	return s.posRepo.GetParkedBillByID(ctx, shop.ID, id)
}

// DeleteParkedBill removes a held cart.
func (s *POSService) DeleteParkedBill(ctx context.Context, shopOwnerUserID, id string) error {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return ErrShopNotFound
		}
		return err
	}

	err = s.posRepo.DeleteParkedBill(ctx, shop.ID, id)
	if err != nil {
		return err
	}

	// Real-Time WebSocket broadcast of deletion to all connected floor staff & cashiers
	wsHub := GetWebSocketHub(nil)
	if wsHub != nil {
		wsHub.BroadcastToShop(shop.ID, "POS_PARKED_BILL_DELETED", map[string]interface{}{
			"id":      id,
			"shop_id": shop.ID,
		})
	}

	return nil
}

// CancelBill voids a completed bill, restocks inventory, and adjusts Khata balance if credit sale.
func (s *POSService) CancelBill(ctx context.Context, shopOwnerUserID, billNumber, reason string) error {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return ErrShopNotFound
		}
		return err
	}

	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "Cancelled by cashier at counter"
	}

	if err := s.posRepo.CancelBill(ctx, shop.ID, billNumber, cleanReason); err != nil {
		return err
	}
	InvalidateAnalyticsCache(shop.ID)
	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToShop(shop.ID, "POS_BILL_CANCELLED", map[string]interface{}{
		"shop_id":     shop.ID,
		"bill_number": billNumber,
	})
	wsHub.BroadcastToShop(shop.ID, "KHATA_MUTATED", map[string]interface{}{
		"shop_id":     shop.ID,
		"bill_number": billNumber,
	})
	return nil
}

// GetCustomerCreditCheck retrieves a customer's registered name, current credit balance, and credit limit.
func (s *POSService) GetCustomerCreditCheck(ctx context.Context, shopOwnerUserID, phone string) (map[string]interface{}, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	name, balance, limit, err := s.posRepo.GetCustomerCreditStatus(ctx, shop.ID, phone)
	if err != nil {
		return nil, err
	}

	availableCredit := limit - balance
	if availableCredit < 0 {
		availableCredit = 0
	}

	return map[string]interface{}{
		"phone":             phone,
		"customer_name":     name,
		"current_balance":   balance,
		"credit_limit":      limit,
		"available_credit":  availableCredit,
		"is_registered":     name != "",
		"is_limit_exceeded": limit > 0 && balance >= limit,
	}, nil
}

var (
	prefixQtyRegex     = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*(kgs?|g(?:ms?|rams?)?|l(?:trs?|iters?|itres?)?|ml|pkts?|packets?|pcs?|pieces?|box(?:es)?|bottles?)?\s*(?:of\s+)?(.+)$`)
	suffixQtyRegex     = regexp.MustCompile(`(?i)^(.+?)\s+([0-9]+(?:\.[0-9]+)?)\s*(kgs?|g(?:ms?|rams?)?|l(?:trs?|iters?|itres?)?|ml|pkts?|packets?|pcs?|pieces?|box(?:es)?|bottles?)?$`)
	bulletCleanerRegex = regexp.MustCompile(`^[\s*•\-–—#0-9.)]+`)
)

// ParseParchi transforms raw multiline grocery lists pasted from WhatsApp into a draft POS cart.
func (s *POSService) ParseParchi(ctx context.Context, shopOwnerUserID string, req dto.ParseParchiRequest) (*dto.ParseParchiResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	rawLines := strings.Split(req.RawText, "\n")
	var matchedItems []*dto.ParsedParchiItem
	var unmatchedLines []*dto.UnmatchedParchiLine
	var readyCartItems []dto.POSSaleItemRequest
	var estimatedTotal float64
	type parchiJob struct {
		trimmed string
		term    string
		qty     int
		unit    string
		tokens  []string
	}

	type parchiResult struct {
		bestMatch *model.Product
		unmatched *dto.UnmatchedParchiLine
	}

	totalLines := 0
	var jobs []parchiJob
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		totalLines++

		// Clean bullet points e.g. "1.", "1)", "-", "*"
		cleaned := bulletCleanerRegex.ReplaceAllString(trimmed, "")
		cleaned = strings.TrimSpace(cleaned)
		if cleaned == "" {
			cleaned = trimmed
		}

		qtyStr := "1"
		unit := ""
		term := cleaned

		if match := prefixQtyRegex.FindStringSubmatch(cleaned); len(match) == 4 {
			qtyStr = match[1]
			unit = strings.ToLower(match[2])
			term = strings.TrimSpace(match[3])
		} else if match := suffixQtyRegex.FindStringSubmatch(cleaned); len(match) == 4 {
			term = strings.TrimSpace(match[1])
			qtyStr = match[2]
			unit = strings.ToLower(match[3])
		}

		qtyFloat, _ := strconv.ParseFloat(qtyStr, 64)
		qty := int(math.Round(qtyFloat))
		if qty <= 0 {
			qty = 1
		}

		// Tokenize search term
		words := strings.Fields(term)
		var tokens []string
		for _, w := range words {
			wLower := strings.ToLower(w)
			// Filter trivial stop words
			if wLower != "and" && wLower != "ke" && wLower != "ki" && wLower != "ka" && len(wLower) >= 2 {
				tokens = append(tokens, wLower)
			}
		}
		if len(tokens) == 0 {
			tokens = []string{term}
		}

		jobs = append(jobs, parchiJob{
			trimmed: trimmed,
			term:    term,
			qty:     qty,
			unit:    unit,
			tokens:  tokens,
		})
	}

	results := make([]parchiResult, len(jobs))
	if len(jobs) > 0 {
		workerCount := 6
		if len(jobs) < workerCount {
			workerCount = len(jobs)
		}

		jobChan := make(chan int, len(jobs))
		for i := range jobs {
			jobChan <- i
		}
		close(jobChan)

		var wg sync.WaitGroup
		for w := 0; w < workerCount; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobChan {
					j := jobs[idx]
					candidates, err := s.productRepo.FindActiveProductsByTokens(ctx, shop.ID, j.tokens, 3)
					if err != nil || len(candidates) == 0 {
						results[idx] = parchiResult{
							unmatched: &dto.UnmatchedParchiLine{
								OriginalLine: j.trimmed,
								QueryTerm:    j.term,
								Reason:       "No matching product found in shop catalog",
							},
						}
					} else {
						results[idx] = parchiResult{
							bestMatch: candidates[0],
						}
					}
				}
			}()
		}
		wg.Wait()
	}

	for i, j := range jobs {
		res := results[i]
		if res.unmatched != nil {
			unmatchedLines = append(unmatchedLines, res.unmatched)
			continue
		}

		bestMatch := res.bestMatch
		availStock := 0
		if bestMatch.Inventory != nil {
			availStock = bestMatch.Inventory.AvailableQuantity
		}

		lineTotal := bestMatch.Price * float64(j.qty)
		estimatedTotal += lineTotal

		matchedItems = append(matchedItems, &dto.ParsedParchiItem{
			ProductID:         bestMatch.ID,
			ProductName:       bestMatch.Name,
			SKU:               bestMatch.SKU,
			RequestedQuantity: j.qty,
			ParsedUnit:        j.unit,
			UnitPrice:         bestMatch.Price,
			TotalPrice:        lineTotal,
			AvailableStock:    availStock,
			InStock:           availStock >= j.qty,
		})

		readyCartItems = append(readyCartItems, dto.POSSaleItemRequest{
			ProductID: bestMatch.ID,
			Quantity:  float64(j.qty),
		})
	}

	if matchedItems == nil {
		matchedItems = []*dto.ParsedParchiItem{}
	}
	if unmatchedLines == nil {
		unmatchedLines = []*dto.UnmatchedParchiLine{}
	}

	return &dto.ParseParchiResponse{
		TotalLinesParsed:     totalLines,
		MatchedCount:         len(matchedItems),
		UnmatchedCount:       len(unmatchedLines),
		EstimatedTotalAmount: math.Round(estimatedTotal*100) / 100,
		MatchedItems:         matchedItems,
		UnmatchedLines:       unmatchedLines,
		ReadyCart: &dto.CreatePOSSaleRequest{
			PaymentMethod: "cash",
			Items:         readyCartItems,
		},
	}, nil
}

// GetWeeklyScorecard returns a weekly executive business health and net khata cash flow summary.
func (s *POSService) GetWeeklyScorecard(ctx context.Context, shopOwnerUserID string) (*dto.WeeklyScorecardResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	res, err := s.posRepo.GetWeeklyScorecardData(ctx, shop.ID)
	if err != nil {
		return nil, err
	}
	res.ShopName = shop.Name

	netSign := "+"
	if res.NetKhataCashFlow < 0 {
		netSign = "-"
	}

	summaryText := fmt.Sprintf(
		"📊 *Weekly Business Scorecard - %s*\n🗓️ *Period*: %s\n\n💰 *Total Revenue*: Rs.%.2f (%+.1f%% vs last week)\n🛒 *Orders*: %d | *Avg Basket*: Rs.%.2f\n\n💳 *Payment Tender Breakdown*:\n- 💵 Cash: Rs.%.2f\n- 📱 UPI / Online: Rs.%.2f\n- 📝 New Khata Credit: Rs.%.2f\n\n⚖️ *Khata Health & Recovery*:\n- 📥 Recovered Udhar: Rs.%.2f\n- 📤 New Udhar Issued: Rs.%.2f\n- 🔄 Net Cash Flow: %sRs.%.2f\n  *(%s)*\n",
		shop.Name, res.CurrentWeekRange, res.CurrentWeekRevenue, res.GrowthPercentage,
		res.TotalBillsCount, res.AverageOrderValue,
		res.CashCollected, res.OnlineCollected, res.KhataNewCreditIssued,
		res.KhataRecoveredCash, res.KhataNewCreditIssued,
		netSign, math.Abs(res.NetKhataCashFlow), res.KhataHealthStatus,
	)

	if len(res.TopSellingProducts) > 0 {
		summaryText += "\n🏆 *Top Velocity Products*:\n"
		for i, p := range res.TopSellingProducts {
			summaryText += fmt.Sprintf("%d. %s (%d sold - Rs.%.2f)\n", i+1, p.ProductName, p.UnitsSold, p.TotalSales)
		}
	}

	if res.OutOfStockSellersCount > 0 {
		summaryText += fmt.Sprintf("\n⚠️ *Action Required*: %d top-selling items are currently OUT OF STOCK!\n", res.OutOfStockSellersCount)
	}

	res.WhatsAppSummaryCopy = summaryText
	res.WhatsAppShareURL = fmt.Sprintf("https://wa.me/?text=%s", url.QueryEscape(summaryText))

	return res, nil
}

// GetCustomerRecentBasket retrieves the customer's previous grocery purchase to enable 1-click repeat reordering.
func (s *POSService) GetCustomerRecentBasket(ctx context.Context, shopOwnerUserID, customerPhone string) (*dto.CustomerRecentBasketResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	cleanPhone := strings.TrimSpace(customerPhone)
	if cleanPhone == "" {
		return nil, errors.New("customer phone number is required")
	}

	return s.posRepo.GetCustomerLastBasket(ctx, shop.ID, cleanPhone)
}

// ProcessPOSReturn processes customer product returns, restocks items, and credits cash, khata, or store credit notes.
func (s *POSService) ProcessPOSReturn(ctx context.Context, shopOwnerUserID string, req dto.ProcessPOSReturnRequest) (*dto.ProcessPOSReturnResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	tx, err := s.posRepo.BeginTx(ctx)
	if err != nil {
		return nil, errors.New("failed to begin transaction")
	}
	defer tx.Rollback(ctx)

	returnNumber := generateReturnNumber()
	creditNoteCode := ""
	if req.RefundMode == "credit_note" {
		creditNoteCode = generateCreditNoteCode()
	}

	bill, totalRefund, restockedCount, err := s.posRepo.ProcessPOSReturnWithTx(ctx, tx, shop.ID, returnNumber, creditNoteCode, req)
	if err != nil {
		return nil, err
	}

	message := ""
	switch req.RefundMode {
	case "khata":
		if bill.CustomerPhone != "" && s.khataRepo != nil {
			if _, khataErr := s.khataRepo.RecordTransactionWithTx(
				ctx,
				tx,
				shop.ID,
				bill.CustomerPhone,
				"Valued Customer",
				model.KhataTxTypeReceivePayment,
				totalRefund,
				fmt.Sprintf("Return %s on Bill %s", returnNumber, bill.BillNumber),
				bill.BillNumber,
				"return_credit",
				"",
				"",
			); khataErr != nil {
				return nil, fmt.Errorf("failed to credit customer khata: %w", khataErr)
			}
			message = fmt.Sprintf("Refund of Rs.%.2f successfully credited to customer's Khata account.", totalRefund)
		} else {
			message = fmt.Sprintf("Customer has no phone number on record; processed as store credit Rs.%.2f.", totalRefund)
		}
	case "credit_note":
		message = fmt.Sprintf("Store Credit Note %s issued for Rs.%.2f (Valid for next purchase).", creditNoteCode, totalRefund)
	case "cash":
		message = fmt.Sprintf("Cash refund of Rs.%.2f paid from cash counter.", totalRefund)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("failed to commit return transaction")
	}

	InvalidateAnalyticsCache(shop.ID)
	s.shopRepo.InvalidateShopCache()

	InvalidateAnalyticsCache(shop.ID)
	s.shopRepo.InvalidateShopCache()

	// Build WhatsApp return receipt copy
	waMsg := fmt.Sprintf("🛍️ *Return Receipt - %s*\nReturn No: %s\nOriginal Bill: %s\nItems Returned: %d\nRefund Mode: %s\nTotal Refund: Rs.%.2f\n%s\nThank you!",
		shop.Name, returnNumber, bill.BillNumber, restockedCount, strings.ToUpper(req.RefundMode), totalRefund, message)
	waURL := fmt.Sprintf("https://wa.me/%s?text=%s", strings.TrimPrefix(bill.CustomerPhone, "+"), url.QueryEscape(waMsg))

	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToShop(shop.ID, "POS_RETURN_COMPLETED", map[string]interface{}{
		"return_number":   returnNumber,
		"bill_number":     bill.BillNumber,
		"total_refund":    totalRefund,
		"refund_mode":     req.RefundMode,
		"restocked_count": restockedCount,
	})
	if req.RefundMode == "khata" {
		wsHub.BroadcastToShop(shop.ID, "KHATA_MUTATED", map[string]interface{}{
			"customer_phone": bill.CustomerPhone,
			"delta":          -totalRefund,
		})
	}
	for _, itm := range req.Items {
		if itm.ProductID != "" {
			wsHub.BroadcastToShopAndStorefront(shop.ID, shop.Slug, "STOCK_CHANGED", map[string]interface{}{
				"product_id": itm.ProductID,
				"shop_id":    shop.ID,
			})
		}
	}

	return &dto.ProcessPOSReturnResponse{
		ReturnNumber:        returnNumber,
		BillNumber:          bill.BillNumber,
		CustomerPhone:       bill.CustomerPhone,
		RefundMode:          req.RefundMode,
		TotalRefundAmount:   totalRefund,
		RestockedItemsCount: restockedCount,
		CreditNoteCode:      creditNoteCode,
		Message:             message,
		WhatsAppReceiptURL:  waURL,
		ProcessedAt:         time.Now().Format("02-Jan-2006 15:04:05"),
	}, nil
}

func generateReturnNumber() string {
	n, err := rand.Int(rand.Reader, big.NewInt(9000))
	randPart := int64(1000)
	if err == nil {
		randPart = n.Int64() + 1000
	}
	return fmt.Sprintf("RET-%s-%04d", time.Now().Format("060102"), randPart)
}

func generateCreditNoteCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(9000))
	randPart := int64(1000)
	if err == nil {
		randPart = n.Int64() + 1000
	}
	return fmt.Sprintf("CN-%s-%04d", time.Now().Format("060102"), randPart)
}

// ListBills returns paginated sales history with today summary metrics.
func (s *POSService) ListBills(ctx context.Context, shopOwnerUserID string, page, limit int, dateFilter string) (*dto.POSBillListResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}
	return s.posRepo.ListBills(ctx, shop.ID, page, limit, dateFilter)
}
