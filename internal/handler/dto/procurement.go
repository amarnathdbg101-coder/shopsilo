// Package dto handles request/response transfer objects.
package dto

// CreateProcurementItemRequest defines the input required to add an item to the procurement list.
type CreateProcurementItemRequest struct {
	Name           string  `json:"name" validate:"required,min=1,max=255"`
	Category       string  `json:"category"`
	Qty            string  `json:"qty" validate:"required,min=1,max=100"`
	EstimatedPrice float64 `json:"estimated_price"`
	ActualPrice    float64 `json:"actual_price"`
	DealerName     string  `json:"dealer_name"`
	DealerPhone    string  `json:"dealer_phone"`
	Notes          string  `json:"notes"`
	IsCompleted    bool    `json:"is_completed"`
}

// BatchCreateProcurementRequest defines the input to add multiple items to the procurement list in 1 batch.
type BatchCreateProcurementRequest struct {
	Items []CreateProcurementItemRequest `json:"items" validate:"required,min=1,dive"`
}

// UpdateProcurementItemRequest defines the input to modify an existing procurement item.
type UpdateProcurementItemRequest struct {
	Name           *string  `json:"name,omitempty"`
	Category       *string  `json:"category,omitempty"`
	Qty            *string  `json:"qty,omitempty"`
	EstimatedPrice *float64 `json:"estimated_price,omitempty"`
	ActualPrice    *float64 `json:"actual_price,omitempty"`
	DealerName     *string  `json:"dealer_name,omitempty"`
	DealerPhone    *string  `json:"dealer_phone,omitempty"`
	Notes          *string  `json:"notes,omitempty"`
	IsCompleted    *bool    `json:"is_completed,omitempty"`
}

// CreateWholesalerRequest defines the input required to add a permanent wholesaler.
type CreateWholesalerRequest struct {
	Name    string `json:"name" validate:"required,min=1,max=255"`
	Phone   string `json:"phone"`
	Address string `json:"address"`
	GSTIN   string `json:"gstin"`
	Notes   string `json:"notes"`
}

// UpdateWholesalerRequest defines the input to modify an existing wholesaler.
type UpdateWholesalerRequest struct {
	Name    *string `json:"name,omitempty"`
	Phone   *string `json:"phone,omitempty"`
	Address *string `json:"address,omitempty"`
	GSTIN   *string `json:"gstin,omitempty"`
	Notes   *string `json:"notes,omitempty"`
}
