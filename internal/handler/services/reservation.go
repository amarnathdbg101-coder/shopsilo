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
	"shopMe/internal/utils"
	"strconv"
	"strings"
	"time"
)

type ReservationService struct {
	resRepo     *repository.ReservationRepo
	shopRepo    *repository.ShopRepo
	productRepo *repository.ProductRepo
	userRepo    *repository.UserRepo
}

func (s *ReservationService) SetUserRepo(userRepo *repository.UserRepo) {
	s.userRepo = userRepo
}

func NewReservationService(
	resRepo *repository.ReservationRepo,
	shopRepo *repository.ShopRepo,
	productRepo *repository.ProductRepo,
) *ReservationService {
	return &ReservationService{
		resRepo:     resRepo,
		shopRepo:    shopRepo,
		productRepo: productRepo,
	}
}

func generatePickupCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	}
	return fmt.Sprintf("%06d", n.Int64()+100000)
}

func generateReservationNumber() string {
	n, err := rand.Int(rand.Reader, big.NewInt(9000))
	randPart := int64(1000)
	if err == nil {
		randPart = n.Int64() + 1000
	}
	return fmt.Sprintf("HLD-%d-%04d", time.Now().Unix()%100000, randPart)
}

// validateCreateReservationInput validates and normalizes customer reservation input.
func validateCreateReservationInput(userID string, input *dto.CreateReservationRequest) error {
	if strings.TrimSpace(userID) == "" {
		return ErrUserNotFound
	}
	if strings.TrimSpace(input.ProductID) == "" {
		return errors.New("product_id is required")
	}
	if input.Quantity == 0 {
		input.Quantity = 1
	} else if input.Quantity < 0 || input.Quantity > 500 {
		return errors.New("quantity must be between 1 and 500")
	}
	input.Notes = strings.TrimSpace(input.Notes)
	if len(input.Notes) > 1000 {
		input.Notes = input.Notes[:1000]
	}
	return nil
}

// normalizeVerifyCode validates and normalizes pickup code / reservation number inputs.
func normalizeVerifyCode(pickupCode, reservationNumber string) (string, string, error) {
	code := strings.TrimSpace(pickupCode)
	resNum := strings.TrimSpace(reservationNumber)
	if strings.TrimSpace(strings.TrimPrefix(code, "#")) == "" && strings.TrimSpace(strings.TrimPrefix(resNum, "#")) == "" {
		return "", "", ErrInvalidVerificationCode
	}
	if code != "" && resNum == "" {
		resNum = code
	} else if resNum != "" && code == "" {
		code = resNum
	}
	return code, resNum, nil
}

// CreateReservation lets a customer place an in-store hold on a product.
func (s *ReservationService) CreateReservation(ctx context.Context, userID string, input dto.CreateReservationRequest) (*model.Reservation, error) {
	if err := validateCreateReservationInput(userID, &input); err != nil {
		return nil, err
	}

	// 0. Verify customer account exists & is active
	if s.userRepo != nil {
		user, err := s.userRepo.FindByID(ctx, userID)
		if err != nil || user == nil {
			return nil, ErrUserNotFound
		}
		if !user.IsActive {
			return nil, ErrAccountInactive
		}
	}

	// 1. Fetch product
	prod, err := s.productRepo.FindByID(ctx, input.ProductID)
	if err != nil {
		return nil, errors.New("product not found or unavailable")
	}
	if !prod.IsActive {
		return nil, errors.New("product is currently unavailable")
	}

	// 1b. Enforce max active reservations per customer to prevent stock hoarding
	if activeCount, countErr := s.resRepo.CountActiveByUserID(ctx, userID); countErr == nil && activeCount >= 5 {
		return nil, ErrMaxActiveReservations
	}

	// 2. Fetch and verify shop
	shop, err := s.shopRepo.FindByID(ctx, prod.ShopID)
	if err != nil {
		return nil, ErrShopNotFound
	}
	if !shop.IsActive {
		return nil, errors.New("shop is currently inactive")
	}

	// 3. Default hold duration: 4 hours (bounds: 1-24)
	holdHours := input.HoldHours
	if holdHours < 1 || holdHours > 24 {
		holdHours = 4
	}

	paymentMethod := strings.ToUpper(strings.TrimSpace(input.PaymentMethod))
	if paymentMethod == "" {
		paymentMethod = "PAY_AT_STORE"
	}
	paymentStatus := "UNPAID"
	if paymentMethod == "UPI_QR" {
		if strings.TrimSpace(shop.UPIID) == "" {
			return nil, errors.New("shop has not configured a UPI ID for online payment")
		}
		paymentStatus = "PAYMENT_PENDING"
	}

	reservation := &model.Reservation{
		ReservationNumber: generateReservationNumber(),
		UserID:            userID,
		ShopID:            prod.ShopID,
		ProductID:         prod.ID,
		Quantity:          input.Quantity,
		PickupCode:        generatePickupCode(),
		Status:            "active",
		ExpiresAt:         time.Now().Add(time.Duration(holdHours) * time.Hour),
		Notes:             strings.TrimSpace(input.Notes),
		PaymentMethod:     paymentMethod,
		PaymentStatus:     paymentStatus,
	}

	tx, err := s.resRepo.BeginTx(ctx)
	if err != nil {
		return nil, errors.New("failed to start database transaction")
	}
	defer tx.Rollback(ctx)

	created, err := s.resRepo.CreateWithTx(ctx, tx, reservation)
	if err != nil {
		if errors.Is(err, repository.ErrInsufficientStock) {
			return nil, ErrProductOutOfStock
		}
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("failed to commit reservation")
	}

	// Return enriched reservation
	fullRes, err := s.resRepo.FindByID(ctx, created.ID)
	if err != nil {
		return created, nil
	}

	enrichShop(fullRes.Shop)
	populateReservationUPI(fullRes)

	productImg := ""
	if len(prod.Images) > 0 {
		productImg = prod.Images[0]
	}

	// Broadcast Complete Real-Time Order & Pickup Alert to Counter in 0ms!
	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToShop(prod.ShopID, "NEW_RESERVATION", map[string]interface{}{
		"id":                 fullRes.ID,
		"reservation_number": fullRes.ReservationNumber,
		"pickup_code":        fullRes.PickupCode,
		"product_id":         prod.ID,
		"product_name":       prod.Name,
		"product_image":      productImg,
		"quantity":           fullRes.Quantity,
		"unit_price":         prod.Price,
		"total_price":        prod.Price * float64(fullRes.Quantity),
		"customer_name":      fullRes.CustomerName,
		"customer_phone":     fullRes.CustomerPhone,
		"notes":              fullRes.Notes,
		"status":             fullRes.Status,
		"payment_method":     fullRes.PaymentMethod,
		"payment_status":     fullRes.PaymentStatus,
		"upi_ref_no":         fullRes.UPIRefNo,
		"created_at":         fullRes.CreatedAt.In(utils.IndianLocation).Format(time.RFC3339),
		"expires_at":         fullRes.ExpiresAt.In(utils.IndianLocation).Format(time.RFC3339),
		"created_at_display": fullRes.CreatedAt.In(utils.IndianLocation).Format("02-Jan 03:04 PM"),
		"expires_at_display": fullRes.ExpiresAt.In(utils.IndianLocation).Format("03:04 PM"),
	})

	return fullRes, nil
}

func (s *ReservationService) ListUserReservations(ctx context.Context, userID string, filter dto.ReservationFilter) (*dto.ReservationPaginationResponse, error) {
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.Limit < 1 || filter.Limit > 50 {
		filter.Limit = 10
	}

	list, totalCount, err := s.resRepo.FindByUserID(ctx, userID, filter)
	if err != nil {
		return nil, err
	}

	for _, r := range list {
		enrichShop(r.Shop)
		populateReservationUPI(r)
	}

	totalPages := 0
	if totalCount > 0 {
		totalPages = int(math.Ceil(float64(totalCount) / float64(filter.Limit)))
	}

	return &dto.ReservationPaginationResponse{
		Reservations: list,
		TotalCount:   totalCount,
		Page:         filter.Page,
		Limit:        filter.Limit,
		TotalPages:   totalPages,
	}, nil
}

func (s *ReservationService) GetReservationByID(ctx context.Context, id, userID string) (*model.Reservation, error) {
	res, err := s.resRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrReservationNotFound) {
			return nil, ErrReservationNotFound
		}
		return nil, err
	}

	if res.UserID != userID {
		return nil, ErrReservationNotFound
	}

	enrichShop(res.Shop)
	populateReservationUPI(res)
	return res, nil
}

func (s *ReservationService) CancelUserReservation(ctx context.Context, id, userID string) (*model.Reservation, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(userID) == "" {
		return nil, ErrReservationNotFound
	}
	tx, err := s.resRepo.BeginTx(ctx)
	if err != nil {
		return nil, errors.New("failed to start transaction")
	}
	defer tx.Rollback(ctx)

	res, err := s.resRepo.CancelWithTx(ctx, tx, id, userID, "")
	if err != nil {
		if errors.Is(err, repository.ErrReservationNotFound) {
			return nil, ErrReservationNotFound
		}
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("failed to commit cancellation")
	}

	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToShop(res.ShopID, "RESERVATION_CANCELLED", map[string]interface{}{
		"id":                 res.ID,
		"reservation_number": res.ReservationNumber,
		"product_id":         res.ProductID,
	})

	return res, nil
}

// ListShopReservations lists incoming customer reservations for the authenticated shop owner.
func (s *ReservationService) ListShopReservations(ctx context.Context, shopOwnerUserID string, filter dto.ReservationFilter) (*dto.ReservationPaginationResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.Limit < 1 || filter.Limit > 50 {
		filter.Limit = 10
	}

	list, totalCount, err := s.resRepo.FindByShopID(ctx, shop.ID, filter)
	if err != nil {
		return nil, err
	}

	totalPages := 0
	if totalCount > 0 {
		totalPages = int(math.Ceil(float64(totalCount) / float64(filter.Limit)))
	}

	return &dto.ReservationPaginationResponse{
		Reservations: list,
		TotalCount:   totalCount,
		Page:         filter.Page,
		Limit:        filter.Limit,
		TotalPages:   totalPages,
	}, nil
}

// VerifyShopReservation validates a customer's 6-digit pickup code at the store counter and completes the hold.
func (s *ReservationService) VerifyShopReservation(ctx context.Context, shopOwnerUserID string, input dto.VerifyReservationRequest) (*model.Reservation, error) {
	code, resNum, err := normalizeVerifyCode(input.PickupCode, input.ReservationNumber)
	if err != nil {
		return nil, err
	}

	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	tx, err := s.resRepo.BeginTx(ctx)
	if err != nil {
		return nil, errors.New("failed to start transaction")
	}
	defer tx.Rollback(ctx)

	completed, err := s.resRepo.VerifyAndCompleteWithTx(ctx, tx, shop.ID, code, resNum)
	if err != nil {
		if errors.Is(err, repository.ErrReservationNotFound) {
			return nil, ErrInvalidVerificationCode
		}
		return nil, err
	}

	// Record completed pickup sale into pos_bills so Daily Revenue, Sales Count, and Receipts sync seamlessly
	var prodName, prodSKU string
	var prodPrice, prodCost float64
	if completed.ProductID != "" {
		_ = tx.QueryRow(ctx, `SELECT name, sku, price, cost_price FROM products WHERE id = $1`, completed.ProductID).Scan(&prodName, &prodSKU, &prodPrice, &prodCost)
	}
	if prodName == "" {
		prodName = "Store Pickup Order"
	}
	unitPrice := prodPrice
	if unitPrice <= 0 {
		unitPrice = 0
	}
	totalAmount := unitPrice * float64(completed.Quantity)
	totalCost := prodCost * float64(completed.Quantity)

	var customerPhone string
	if completed.UserID != "" {
		_ = tx.QueryRow(ctx, `SELECT phone FROM users WHERE id = $1`, completed.UserID).Scan(&customerPhone)
	}
	if customerPhone == "" && completed.Notes != "" {
		re := regexp.MustCompile(`[6-9]\d{9}`)
		if m := re.FindString(completed.Notes); m != "" {
			customerPhone = m
		}
	}

	billNum := fmt.Sprintf("PICKUP-%s", completed.ReservationNumber)
	posPayMethod := "pickup_counter"
	cashAmt := totalAmount
	onlineAmt := 0.0
	if strings.EqualFold(completed.PaymentMethod, "UPI_QR") && strings.EqualFold(completed.PaymentStatus, "VERIFIED") {
		posPayMethod = "upi_pickup"
		cashAmt = 0
		onlineAmt = totalAmount
	}

	var billID string
	billQuery := `
		INSERT INTO pos_bills (
			shop_id, bill_number, customer_phone, subtotal, discount_amount, total_amount, total_cost, payment_method, cash_amount, online_amount, khata_amount, created_at
		)
		VALUES ($1, $2, $3, $4, 0, $4, $5, $6, $7, $8, 0, NOW())
		ON CONFLICT (bill_number) DO NOTHING
		RETURNING id
	`
	if err := tx.QueryRow(ctx, billQuery, shop.ID, billNum, customerPhone, totalAmount, totalCost, posPayMethod, cashAmt, onlineAmt).Scan(&billID); err == nil && billID != "" {
		var pIDParam interface{} = nil
		if completed.ProductID != "" {
			pIDParam = completed.ProductID
		}
		_, _ = tx.Exec(ctx, `
			INSERT INTO pos_bill_items (bill_id, product_id, product_name, product_sku, quantity, unit_price, unit_cost, total_price)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`, billID, pIDParam, prodName, prodSKU, completed.Quantity, unitPrice, prodCost, totalAmount)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("failed to commit verification")
	}

	InvalidateAnalyticsCache(shop.ID)

	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToCustomer(completed.UserID, "RESERVATION_STATUS_MUTATED", map[string]interface{}{
		"id":                 completed.ID,
		"reservation_number": completed.ReservationNumber,
		"status":             "completed",
		"message":            "Your pickup order has been completed at the store counter!",
	})
	wsHub.BroadcastToShop(shop.ID, "POS_SALE_COMPLETED", map[string]interface{}{
		"bill_number":    billNum,
		"total_amount":   totalAmount,
		"payment_method": posPayMethod,
	})

	return completed, nil
}

// CancelShopReservation allows the shopkeeper to cancel an in-store reservation (e.g. damaged or customer no-show).
func (s *ReservationService) CancelShopReservation(ctx context.Context, id, shopOwnerUserID string) (*model.Reservation, error) {
	if strings.TrimSpace(id) == "" {
		return nil, ErrReservationNotFound
	}
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	tx, err := s.resRepo.BeginTx(ctx)
	if err != nil {
		return nil, errors.New("failed to start transaction")
	}
	defer tx.Rollback(ctx)

	cancelled, err := s.resRepo.CancelWithTx(ctx, tx, id, "", shop.ID)
	if err != nil {
		if errors.Is(err, repository.ErrReservationNotFound) {
			return nil, ErrReservationNotFound
		}
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("failed to commit cancellation")
	}

	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToCustomer(cancelled.UserID, "RESERVATION_STATUS_MUTATED", map[string]interface{}{
		"id":                 cancelled.ID,
		"reservation_number": cancelled.ReservationNumber,
		"status":             "cancelled",
		"message":            "Your pickup order was cancelled by the store.",
	})
	wsHub.BroadcastToShop(shop.ID, "STOCK_CHANGED", map[string]interface{}{
		"product_id": cancelled.ProductID,
		"shop_id":    shop.ID,
	})

	return cancelled, nil
}

// buildReservationUPIURL builds an NPCI-compliant UPI deep link for a shop's reservation order.
func buildReservationUPIURL(upiID, shopName, resNumber string, amount float64) string {
	cleanUPI := strings.TrimSpace(upiID)
	if cleanUPI == "" || amount <= 0 {
		return ""
	}
	pn := strings.TrimSpace(shopName)
	if pn == "" {
		pn = "ShopSilo Store"
	}
	tn := fmt.Sprintf("Order %s", strings.TrimSpace(resNumber))
	return fmt.Sprintf(
		"upi://pay?pa=%s&pn=%s&am=%.2f&cu=INR&tn=%s",
		url.QueryEscape(cleanUPI),
		url.QueryEscape(pn),
		amount,
		url.QueryEscape(tn),
	)
}

var upiRefRegex = regexp.MustCompile(`^[A-Z0-9]{8,35}$`)
var payableNoteRegex = regexp.MustCompile(`Payable:\s*₹\s*([0-9]+(?:\.[0-9]+)?)`)

func normalizeUPIRef(raw string) (string, error) {
	cleaned := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
	if !upiRefRegex.MatchString(cleaned) {
		return "", errors.New("valid UTR / UPI reference number (8-35 alphanumeric characters) is required")
	}
	return cleaned, nil
}

func populateReservationUPI(res *model.Reservation) {
	if res == nil {
		return
	}
	// If cart checkout recorded an exact discounted/multi-item Payable amount in notes, honor it for UPI QR & display.
	if res.Notes != "" {
		if m := payableNoteRegex.FindStringSubmatch(res.Notes); len(m) > 1 {
			if parsed, err := strconv.ParseFloat(m[1], 64); err == nil && parsed > 0 {
				res.TotalAmount = parsed
			}
		}
	}
	if res.PaymentMethod != "UPI_QR" || strings.TrimSpace(res.ShopUPIID) == "" {
		return
	}
	shopName := ""
	if res.Shop != nil {
		shopName = res.Shop.Name
	}
	res.UPIPaymentURL = buildReservationUPIURL(res.ShopUPIID, shopName, res.ReservationNumber, res.TotalAmount)
}

// SubmitReservationUPI records a customer's UTR/UPI reference number and notifies the shop counter via WebSocket.
func (s *ReservationService) SubmitReservationUPI(ctx context.Context, id, userID string, input dto.SubmitReservationUPIRequest) (*model.Reservation, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(userID) == "" {
		return nil, ErrReservationNotFound
	}
	cleanRef, err := normalizeUPIRef(input.UPIRefNo)
	if err != nil {
		return nil, err
	}

	tx, err := s.resRepo.BeginTx(ctx)
	if err != nil {
		return nil, errors.New("failed to start transaction")
	}
	defer tx.Rollback(ctx)

	updated, err := s.resRepo.SubmitUPIProofWithTx(ctx, tx, id, userID, cleanRef, input.Notes)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("failed to commit UPI payment submission")
	}

	fullRes, err := s.resRepo.FindByID(ctx, updated.ID)
	if err != nil {
		fullRes = updated
	} else {
		enrichShop(fullRes.Shop)
		populateReservationUPI(fullRes)
	}

	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToShop(fullRes.ShopID, "RESERVATION_PAYMENT_SUBMITTED", map[string]interface{}{
		"id":                 fullRes.ID,
		"reservation_number": fullRes.ReservationNumber,
		"product_name":       fullRes.ProductName,
		"quantity":           fullRes.Quantity,
		"total_price":        fullRes.TotalAmount,
		"customer_name":      fullRes.CustomerName,
		"customer_phone":     fullRes.CustomerPhone,
		"payment_method":     fullRes.PaymentMethod,
		"payment_status":     fullRes.PaymentStatus,
		"upi_ref_no":         fullRes.UPIRefNo,
		"payment_notes":      fullRes.PaymentNotes,
		"created_at_display": fullRes.CreatedAt.In(utils.IndianLocation).Format("02-Jan 03:04 PM"),
	})
	wsHub.BroadcastToCustomer(userID, "RESERVATION_STATUS_MUTATED", map[string]interface{}{
		"id":                 fullRes.ID,
		"reservation_number": fullRes.ReservationNumber,
		"status":             fullRes.Status,
		"payment_status":     fullRes.PaymentStatus,
		"upi_ref_no":         fullRes.UPIRefNo,
		"message":            "UTR submitted! Waiting for shop owner confirmation.",
	})

	return fullRes, nil
}

// VerifyReservationUPI lets the shop owner confirm (APPROVE) or reject (REJECT) a customer's UPI payment proof.
func (s *ReservationService) VerifyReservationUPI(ctx context.Context, id, shopOwnerUserID string, input dto.VerifyReservationUPIRequest) (*model.Reservation, error) {
	if strings.TrimSpace(id) == "" {
		return nil, ErrReservationNotFound
	}
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	action := strings.ToUpper(strings.TrimSpace(input.Action))
	if action != "APPROVE" && action != "REJECT" {
		return nil, errors.New("action must be APPROVE or REJECT")
	}

	tx, err := s.resRepo.BeginTx(ctx)
	if err != nil {
		return nil, errors.New("failed to start transaction")
	}
	defer tx.Rollback(ctx)

	updated, err := s.resRepo.VerifyUPIPaymentWithTx(ctx, tx, id, shop.ID, action, input.Notes)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, errors.New("failed to commit UPI verification")
	}

	fullRes, err := s.resRepo.FindByID(ctx, updated.ID)
	if err != nil {
		fullRes = updated
	} else {
		enrichShop(fullRes.Shop)
		populateReservationUPI(fullRes)
	}

	msg := "Store could not verify your UPI payment. Please check UTR and retry."
	if action == "APPROVE" {
		msg = "Payment confirmed by store! Your order is ready for pickup."
	}

	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToCustomer(fullRes.UserID, "RESERVATION_STATUS_MUTATED", map[string]interface{}{
		"id":                 fullRes.ID,
		"reservation_number": fullRes.ReservationNumber,
		"status":             fullRes.Status,
		"payment_status":     fullRes.PaymentStatus,
		"upi_ref_no":         fullRes.UPIRefNo,
		"payment_notes":      fullRes.PaymentNotes,
		"message":            msg,
	})
	wsHub.BroadcastToShop(shop.ID, "RESERVATION_PAYMENT_VERIFIED", map[string]interface{}{
		"id":                 fullRes.ID,
		"reservation_number": fullRes.ReservationNumber,
		"payment_status":     fullRes.PaymentStatus,
		"upi_ref_no":         fullRes.UPIRefNo,
	})

	return fullRes, nil
}
