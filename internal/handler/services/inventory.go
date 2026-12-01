// Package services handle business logic.
package services

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/model"
	"shopMe/internal/handler/repository"
	"shopMe/internal/utils"
	"strings"
	"time"
)

type InventoryService struct {
	productRepo *repository.ProductRepo
	shopRepo    *repository.ShopRepo
}

func NewInventoryService(productRepo *repository.ProductRepo, shopRepo *repository.ShopRepo) *InventoryService {
	return &InventoryService{
		productRepo: productRepo,
		shopRepo:    shopRepo,
	}
}

// AdjustStock allows shop owner to record wholesale stock arrival (+qty) or audited adjustments.
func (s *InventoryService) AdjustStock(ctx context.Context, shopOwnerUserID string, input dto.AdjustStockRequest) (*model.Inventory, error) {
	if strings.TrimSpace(input.ProductID) == "" {
		return nil, errors.New("product_id is required")
	}
	if input.LowStockThreshold != nil && *input.LowStockThreshold < 0 {
		return nil, errors.New("low_stock_threshold cannot be negative")
	}

	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	inv, err := s.productRepo.AdjustInventoryStockEx(ctx, shop.ID, input.ProductID, input.Adjustment, input.UnitMode, input.LowStockThreshold, input.SaveDefaultReorderPacks)
	if err != nil {
		if errors.Is(err, repository.ErrProductNotFound) {
			return nil, errors.New("product not found in your shop")
		}
		return nil, err
	}

	wsHub := GetWebSocketHub(nil)
	wsHub.BroadcastToShopAndStorefront(shop.ID, shop.Slug, "STOCK_CHANGED", map[string]interface{}{
		"product_id":          input.ProductID,
		"shop_id":             shop.ID,
		"stock":               inv.Quantity,
		"low_stock_threshold": inv.LowStockThreshold,
	})

	InvalidateAnalyticsCache(shop.ID)
	return inv, nil
}

// GetLowStockAlerts returns all products that are at or below the low stock threshold.
func (s *InventoryService) GetLowStockAlerts(ctx context.Context, shopOwnerUserID string) (*dto.LowStockResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	items, err := s.productRepo.GetLowStockProducts(ctx, shop.ID)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []*dto.LowStockProduct{}
	}

	return &dto.LowStockResponse{
		TotalLowStockItems: len(items),
		Items:              items,
	}, nil
}

func (s *InventoryService) DismissStockAlert(ctx context.Context, shopOwnerUserID, productID string) error {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return ErrShopNotFound
		}
		return err
	}

	return s.productRepo.DismissStockAlert(ctx, shop.ID, productID)
}

// GenerateReorderSheetPDF creates a printable wholesale re-order sheet in PDF combining low stock & customer demand.
// Employs bounded concurrency limit and in-memory TTL caching for 0ms repeated downloads.
func (s *InventoryService) GenerateReorderSheetPDF(ctx context.Context, shopOwnerUserID string) ([]byte, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	cacheKey := fmt.Sprintf("reorder_pdf:%s", shop.ID)
	if cachedBytes, found := utils.GetCachedPDF(cacheKey); found {
		return cachedBytes, nil
	}

	items, err := s.productRepo.GetLowStockProducts(ctx, shop.ID)
	if err != nil || items == nil {
		items = []*dto.LowStockProduct{}
	}

	// Include customer demand watchlist items into the Mandi Khareed PDF!
	demandItems, _ := s.productRepo.GetDemandWatchlist(ctx, shop.ID)
	for _, d := range demandItems {
		items = append(items, &dto.LowStockProduct{
			ProductID:           d.ProductID,
			Name:                fmt.Sprintf("%s (%d Demand)", d.ProductName, d.WaitingCustomersCount),
			SKU:                 d.SKU,
			CurrentStock:        d.CurrentStock,
			SuggestedReorderQty: 10,
		})
	}

	pdfBytes, err := utils.RenderPDFWithConcurrencyLimit(ctx, func() ([]byte, error) {
		return utils.GenerateWholesaleReorderPDF(shop, items)
	})
	if err != nil {
		return nil, err
	}

	utils.SetCachedPDF(cacheKey, pdfBytes, 5*time.Minute)
	return pdfBytes, nil
}

// GenerateCustomProcurementPDF generates Base64 PDF payload for custom Mandi Khareed items
func (s *InventoryService) GenerateCustomProcurementPDF(ctx context.Context, shopOwnerUserID string, req dto.CreateProcurementPDFRequest) (*dto.GeneratedPDFResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil && !errors.Is(err, repository.ErrShopNotFound) {
		return nil, err
	}

	// 💡 SMART FALLBACK: If payload items are empty, auto-populate from DB (Low Stock + Customer Demand Watchlist)!
	if len(req.Items) == 0 && shop != nil {
		lowStockItems, _ := s.productRepo.GetLowStockProducts(ctx, shop.ID)
		for _, l := range lowStockItems {
			qtyText := fmt.Sprintf("%d units (Reorder)", l.SuggestedReorderQty)
			if l.SuggestedPackDisplay != "" {
				qtyText = l.SuggestedPackDisplay
			}
			req.Items = append(req.Items, dto.ProcurementPDFItem{
				Name:  l.Name,
				Qty:   qtyText,
				Notes: fmt.Sprintf("In Stock: %d", l.CurrentStock),
			})
		}

		demandItems, _ := s.productRepo.GetDemandWatchlist(ctx, shop.ID)
		for _, d := range demandItems {
			req.Items = append(req.Items, dto.ProcurementPDFItem{
				Name:  d.ProductName,
				Qty:   fmt.Sprintf("%d Customer Demand", d.WaitingCustomersCount),
				Notes: "Out of stock demand",
			})
		}
	}

	pdfBytes, err := utils.RenderPDFWithConcurrencyLimit(ctx, func() ([]byte, error) {
		return utils.GenerateCustomProcurementPDF(shop, req.Title, req.Items)
	})
	if err != nil {
		return nil, err
	}

	b64 := base64.StdEncoding.EncodeToString(pdfBytes)
	filename := fmt.Sprintf("mandi-procurement-sheet-%s.pdf", time.Now().Format("2006-01-02"))

	return &dto.GeneratedPDFResponse{
		Filename:  filename,
		PDFBase64: b64,
		SizeBytes: len(pdfBytes),
	}, nil
}

// GenerateSupplierReorderWhatsApp creates a WhatsApp click-to-chat purchase order message with low stock items.
func (s *InventoryService) GenerateSupplierReorderWhatsApp(ctx context.Context, shopOwnerUserID, supplierPhone string) (*dto.SupplierReorderWhatsAppResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	items, err := s.productRepo.GetLowStockProducts(ctx, shop.ID)
	if err != nil {
		return nil, err
	}

	cleanSupplierPhone := strings.TrimSpace(supplierPhone)
	var digits strings.Builder
	for _, r := range cleanSupplierPhone {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	phone := digits.String()
	if len(phone) == 10 {
		phone = "91" + phone
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Namaste! Wholesale Purchase Order from %s:\n\n", shop.Name))

	if len(items) == 0 {
		sb.WriteString("Sabhi items currently stock me hain. Koi reorder required nahi hai.")
	} else {
		for i, item := range items {
			qtyStr := fmt.Sprintf("%d", item.SuggestedReorderQty)
			if item.SuggestedPackDisplay != "" {
				qtyStr = item.SuggestedPackDisplay
			}
			sb.WriteString(fmt.Sprintf("%d. %s (SKU: %s)\n   Required Qty: %s\n", i+1, item.Name, item.SKU, qtyStr))
		}
		sb.WriteString("\nKripya bill aur delivery time confirm karein. Dhanyawad!")
	}

	msg := sb.String()
	var waURL string
	if phone != "" {
		waURL = fmt.Sprintf("https://wa.me/%s?text=%s", phone, url.QueryEscape(msg))
	} else {
		waURL = fmt.Sprintf("https://api.whatsapp.com/send?text=%s", url.QueryEscape(msg))
	}

	return &dto.SupplierReorderWhatsAppResponse{
		SupplierPhone: cleanSupplierPhone,
		ItemsCount:    len(items),
		OrderMessage:  msg,
		WhatsAppURL:   waURL,
	}, nil
}

// SubscribeStockAlert allows shoppers to get notified when an out-of-stock item is restocked.
func (s *InventoryService) SubscribeStockAlert(ctx context.Context, productID string, input dto.CreateStockAlertRequest) error {
	prod, err := s.productRepo.FindByID(ctx, productID)
	if err != nil {
		if errors.Is(err, repository.ErrProductNotFound) {
			return ErrProductNotFound
		}
		return err
	}

	phone := strings.TrimSpace(input.CustomerPhone)
	name := strings.TrimSpace(input.CustomerName)
	if name == "" {
		name = "Shopper"
	}

	return s.productRepo.CreateStockAlert(ctx, prod.ID, prod.ShopID, phone, name)
}

// GetDemandWatchlist aggregates unnotified customer interest for out-of-stock and low-stock items.
func (s *InventoryService) GetDemandWatchlist(ctx context.Context, shopOwnerUserID string) (*dto.DemandWatchlistResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	items, err := s.productRepo.GetDemandWatchlist(ctx, shop.ID)
	if err != nil {
		return nil, err
	}

	totalWaiting := 0
	for _, it := range items {
		totalWaiting += it.WaitingCustomersCount
		broadcastCopy := fmt.Sprintf(
			"Namaste! Aapne %s ke liye alert lagaya tha. Yeh item ab hamari dukan %s par restock ho chuka hai! Jaldi karein, limited stock available hai.",
			it.ProductName, shop.Name,
		)
		it.WhatsAppBroadcastCopy = broadcastCopy
		it.WhatsAppBroadcastURL = fmt.Sprintf("https://wa.me/?text=%s", url.QueryEscape(broadcastCopy))
	}

	return &dto.DemandWatchlistResponse{
		TotalDemandItems:      len(items),
		TotalWaitingCustomers: totalWaiting,
		Items:                 items,
	}, nil
}

// GetMissingCostProducts returns active products with missing wholesale cost_price so owners can fix profit accuracy.
func (s *InventoryService) GetMissingCostProducts(ctx context.Context, shopOwnerUserID string) (*dto.MissingCostProductsResponse, error) {
	shop, err := s.shopRepo.FindByUserID(ctx, shopOwnerUserID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}

	items, err := s.productRepo.GetMissingCostProducts(ctx, shop.ID)
	if err != nil {
		return nil, err
	}
	return &dto.MissingCostProductsResponse{
		TotalMissingCost: len(items),
		Items:            items,
	}, nil
}
