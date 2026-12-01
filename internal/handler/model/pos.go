// Package model handle database struct.
package model

import "time"

type POSBill struct {
	ID                 string         `json:"id"`
	ShopID             string         `json:"shop_id"`
	BillNumber         string         `json:"bill_number"`
	IdempotencyKey     string         `json:"idempotency_key,omitempty"`
	CustomerPhone      string         `json:"customer_phone,omitempty"`
	CustomerUserID     *string        `json:"customer_user_id,omitempty"`
	Subtotal           float64        `json:"subtotal"`
	DiscountAmount     float64        `json:"discount_amount"`
	TaxAmount          float64        `json:"tax_amount"`
	CGSTAmount         float64        `json:"cgst_amount"`
	SGSTAmount         float64        `json:"sgst_amount"`
	CreditNoteCode     string         `json:"credit_note_code,omitempty"`
	CreditNoteAmount   float64        `json:"credit_note_amount,omitempty"`
	TotalSavings       float64        `json:"total_savings,omitempty"`
	TotalAmount        float64        `json:"total_amount"`
	TotalCost          float64        `json:"total_cost"`
	NetProfit          float64        `json:"net_profit"`
	PaymentMethod      string         `json:"payment_method"` // 'cash', 'upi', 'card', 'split', 'credit'
	CashAmount         float64        `json:"cash_amount"`
	OnlineAmount       float64        `json:"online_amount"`
	KhataAmount        float64        `json:"khata_amount"`
	RefundedAmount     float64        `json:"refunded_amount"`
	Status             string         `json:"status"` // 'completed', 'partially_returned', 'returned', 'cancelled'
	CancellationReason string         `json:"cancellation_reason,omitempty"`
	CancelledAt        *time.Time     `json:"cancelled_at,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
	Items              []*POSBillItem `json:"items,omitempty"`
	Shop               *Shop          `json:"shop,omitempty"`
}

type POSBillItem struct {
	ID               string  `json:"id"`
	BillID           string  `json:"bill_id"`
	ProductID        string  `json:"product_id"`
	ProductName      string  `json:"product_name"`
	ProductSKU       string  `json:"product_sku,omitempty"`
	Quantity         float64 `json:"quantity"`
	ReturnedQuantity float64 `json:"returned_quantity"`
	UnitLabel        string  `json:"unit_label,omitempty"`
	UnitPrice        float64 `json:"unit_price"`
	UnitCost         float64 `json:"unit_cost"`
	GSTRate          float64 `json:"gst_rate"`
	HSNCode          string  `json:"hsn_code,omitempty"`
	TaxAmount        float64 `json:"tax_amount"`
	MRPSavings       float64 `json:"mrp_savings,omitempty"`
	TotalPrice       float64 `json:"total_price"`
	RemainingStock   float64 `json:"remaining_stock,omitempty"`
	TrackExpiry      bool    `json:"-"`
}

type DailySalesSummary struct {
	Date         string  `json:"date"`
	TotalBills   int     `json:"total_bills"`
	TotalRevenue float64 `json:"total_revenue"`
	TotalCost    float64 `json:"total_cost"`
	TotalProfit  float64 `json:"total_profit"`
	CashTotal    float64 `json:"cash_total"`
	UPITotal     float64 `json:"upi_total"`
	CardTotal    float64 `json:"card_total"`
}
