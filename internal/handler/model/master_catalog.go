package model

import "time"

// MasterCatalogProduct represents a standardized, verified product in the global catalog.
type MasterCatalogProduct struct {
	ID                string                 `json:"id"`
	Barcode           string                 `json:"barcode"`
	Name              string                 `json:"name"`
	Brand             string                 `json:"brand"`
	Category          string                 `json:"category"`
	Unit              string                 `json:"unit"`
	BaseUnit          string                 `json:"base_unit,omitempty"`
	PackUnit          string                 `json:"pack_unit,omitempty"`
	PackSize          float64                `json:"pack_size,omitempty"`
	Weight            float64                `json:"weight,omitempty"`
	MRP               float64                `json:"mrp"`
	SellingPrice      float64                `json:"selling_price"`
	Description       string                 `json:"description,omitempty"`
	ImageURL          string                 `json:"image_url"`
	Images            []string               `json:"images,omitempty"`
	Attributes        map[string]interface{} `json:"attributes,omitempty"`
	HSNCode           string                 `json:"hsn_code,omitempty"`
	GSTRate           float64                `json:"gst_rate"`
	IsTaxInclusive    bool                   `json:"is_tax_inclusive"`
	TrackExpiry       bool                   `json:"track_expiry"`
	Source            string                 `json:"source"`
	TrustScore        int                    `json:"trust_score"`
	IsVerified        bool                   `json:"is_verified"`
	IsBarcodeApproved bool                   `json:"is_barcode_approved"`
	ApprovalStatus    string                 `json:"approval_status,omitempty"`
	ScanCount         int                    `json:"scan_count"`
	CreatedAt         time.Time              `json:"created_at"`
	UpdatedAt         time.Time              `json:"updated_at"`
}

// BarcodeSubmissionItem represents a merchant-uploaded product queued for Admin barcode approval.
type BarcodeSubmissionItem struct {
	ProductID             string                 `json:"product_id"`
	ShopID                string                 `json:"shop_id"`
	ShopName              string                 `json:"shop_name"`
	Barcode               string                 `json:"barcode"`
	Name                  string                 `json:"name"`
	Brand                 string                 `json:"brand"`
	Category              string                 `json:"category"`
	Description           string                 `json:"description"`
	Unit                  string                 `json:"unit"`
	BaseUnit              string                 `json:"base_unit"`
	PackUnit              string                 `json:"pack_unit"`
	PackSize              float64                `json:"pack_size"`
	Weight                float64                `json:"weight"`
	HSNCode               string                 `json:"hsn_code"`
	GSTRate               float64                `json:"gst_rate"`
	IsTaxInclusive        bool                   `json:"is_tax_inclusive"`
	TrackExpiry           bool                   `json:"track_expiry"`
	Images                []string               `json:"images"`
	Attributes            map[string]interface{} `json:"attributes"`
	BarcodeApprovalStatus string                 `json:"barcode_approval_status"`
	CreatedAt             time.Time              `json:"created_at"`
}

// ApproveBarcodeRequest allows Admin to edit details before approving a product for global barcode fast-add.
type ApproveBarcodeRequest struct {
	Name           string                 `json:"name"`
	Brand          string                 `json:"brand"`
	Category       string                 `json:"category"`
	Description    string                 `json:"description"`
	Unit           string                 `json:"unit"`
	BaseUnit       string                 `json:"base_unit"`
	PackUnit       string                 `json:"pack_unit"`
	PackSize       float64                `json:"pack_size"`
	Weight         float64                `json:"weight"`
	HSNCode        string                 `json:"hsn_code"`
	GSTRate        float64                `json:"gst_rate"`
	IsTaxInclusive *bool                  `json:"is_tax_inclusive,omitempty"`
	TrackExpiry    *bool                  `json:"track_expiry,omitempty"`
	Images         []string               `json:"images,omitempty"`
	Attributes     map[string]interface{} `json:"attributes,omitempty"`
}
