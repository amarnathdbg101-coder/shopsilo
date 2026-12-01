// Package dto handle request and response struct.
package dto

import (
	"encoding/json"
	"strings"
)

type AdjustStockRequest struct {
	ProductID               string   `json:"product_id" validate:"required,uuid"`
	Adjustment              int      `json:"adjustment" validate:"required"` // e.g. +50 or -5 (or +2 if unit_mode="pack")
	UnitMode                string   `json:"unit_mode,omitempty" validate:"omitempty,oneof=base pack"`
	LowStockThreshold       *int     `json:"low_stock_threshold,omitempty" validate:"omitempty,gte=0,lte=1000"`
	SaveDefaultReorderPacks *float64 `json:"save_default_reorder_packs,omitempty" validate:"omitempty,gte=0"`
	Notes                   string   `json:"notes,omitempty" validate:"omitempty,max=200"`
}

type LowStockProduct struct {
	ProductID            string  `json:"product_id"`
	Name                 string  `json:"name"`
	SKU                  string  `json:"sku"`
	CurrentStock         int     `json:"current_stock"`
	ReservedStock        int     `json:"reserved_stock"`
	AvailableStock       int     `json:"available_stock"`
	LowStockThreshold    int     `json:"low_stock_threshold"`
	Price                float64 `json:"price"`
	BaseUnit             string  `json:"base_unit,omitempty"`
	PackUnit             string  `json:"pack_unit,omitempty"`
	PackSize             float64 `json:"pack_size,omitempty"`
	DefaultReorderPacks  float64 `json:"default_reorder_packs,omitempty"`
	SuggestedReorderQty  int     `json:"suggested_reorder_qty"`
	SuggestedPackDisplay string  `json:"suggested_pack_display,omitempty"`
}

// MissingCostProductItem highlights active products without wholesale cost_price so profit reports stay accurate.
type MissingCostProductItem struct {
	ProductID    string  `json:"product_id"`
	Name         string  `json:"name"`
	SKU          string  `json:"sku"`
	SellingPrice float64 `json:"selling_price"`
	CurrentStock int     `json:"current_stock"`
}

type MissingCostProductsResponse struct {
	TotalMissingCost int                       `json:"total_missing_cost"`
	Items            []*MissingCostProductItem `json:"items"`
}

type LowStockResponse struct {
	TotalLowStockItems int                `json:"total_low_stock_items"`
	Items              []*LowStockProduct `json:"items"`
}

type SupplierReorderWhatsAppResponse struct {
	SupplierPhone string `json:"supplier_phone"`
	ItemsCount    int    `json:"items_count"`
	OrderMessage  string `json:"order_message"`
	WhatsAppURL   string `json:"whatsapp_url"`
}

// CreateStockAlertRequest is submitted by shoppers to get notified when an out-of-stock item is back.
type CreateStockAlertRequest struct {
	CustomerPhone string `json:"customer_phone" validate:"required,min=10,max=15"`
	CustomerName  string `json:"customer_name,omitempty" validate:"omitempty,max=100"`
}

// DemandWatchlistItem represents an out-of-stock or low-stock product with customer pre-orders/interest.
type DemandWatchlistItem struct {
	ProductID             string `json:"product_id"`
	ProductName           string `json:"product_name"`
	SKU                   string `json:"sku"`
	CurrentStock          int    `json:"current_stock"`
	WaitingCustomersCount int    `json:"waiting_customers_count"`
	WhatsAppBroadcastCopy string `json:"whatsapp_broadcast_copy"`
	WhatsAppBroadcastURL  string `json:"whatsapp_broadcast_url"`
}

// DemandWatchlistResponse summarizes all unmet customer demand for wholesale purchase prioritization.
type DemandWatchlistResponse struct {
	TotalDemandItems      int                    `json:"total_demand_items"`
	TotalWaitingCustomers int                    `json:"total_waiting_customers"`
	Items                 []*DemandWatchlistItem `json:"items"`
}

type ProcurementPDFItem struct {
	Name           string `json:"name"`
	Category       string `json:"category,omitempty"`
	Qty            string `json:"qty"`
	EstimatedPrice string `json:"estimated_price,omitempty"`
	Dealer         string `json:"dealer,omitempty"`
	Notes          string `json:"notes,omitempty"`
}

func (p ProcurementPDFItem) IsValid() bool {
	return strings.TrimSpace(p.Name) != "" || strings.TrimSpace(p.Notes) != "" || strings.TrimSpace(p.Category) != ""
}

// UnmarshalJSON custom deserializer to accept name, product_name, item_name, title or item keys seamlessly
func (p *ProcurementPDFItem) UnmarshalJSON(data []byte) error {
	type Alias ProcurementPDFItem
	aux := &struct {
		ProductName string `json:"product_name"`
		ItemName    string `json:"item_name"`
		Title       string `json:"title"`
		Item        string `json:"item"`
		DealerName  string `json:"dealer_name"`
		Wholesaler  string `json:"wholesaler"`
		Price       string `json:"price"`
		Rate        string `json:"rate"`
		Quantity    string `json:"quantity"`
		*Alias
	}{
		Alias: (*Alias)(p),
	}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	if p.Name == "" {
		if aux.ProductName != "" {
			p.Name = aux.ProductName
		} else if aux.ItemName != "" {
			p.Name = aux.ItemName
		} else if aux.Title != "" {
			p.Name = aux.Title
		} else if aux.Item != "" {
			p.Name = aux.Item
		} else if p.Notes != "" {
			p.Name = p.Notes
		} else if p.Category != "" && strings.ToLower(p.Category) != "general store" {
			p.Name = p.Category
		}
	}

	if strings.TrimSpace(p.Qty) == "" {
		if strings.TrimSpace(aux.Quantity) != "" {
			p.Qty = aux.Quantity
		} else {
			p.Qty = "1"
		}
	}

	if p.Dealer == "" {
		if aux.DealerName != "" {
			p.Dealer = aux.DealerName
		} else if aux.Wholesaler != "" {
			p.Dealer = aux.Wholesaler
		}
	}

	if p.EstimatedPrice == "" {
		if aux.Price != "" {
			p.EstimatedPrice = aux.Price
		} else if aux.Rate != "" {
			p.EstimatedPrice = aux.Rate
		}
	}

	return nil
}

type CreateProcurementPDFRequest struct {
	Title string               `json:"title,omitempty"`
	Items []ProcurementPDFItem `json:"items"`
}

type GeneratedPDFResponse struct {
	Filename  string `json:"filename"`
	PDFBase64 string `json:"pdf_base64"`
	SizeBytes int    `json:"size_bytes"`
}
