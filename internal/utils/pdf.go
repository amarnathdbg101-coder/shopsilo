// Package utils provides helper utilities.
package utils

import (
	"errors"
	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/model"
)

var (
	errNilShop           = errors.New("cannot generate PDF for nil shop")
	errEmptyReorderItems = errors.New("cannot generate wholesale reorder PDF with empty items list")
	errEmptyProcurement  = errors.New("cannot generate procurement PDF with empty items list")
)

// GenerateWholesaleReorderPDF generates a ready-to-print PDF purchase order sheet for wholesale suppliers in pure Go.
func GenerateWholesaleReorderPDF(shop *model.Shop, items []*dto.LowStockProduct) ([]byte, error) {
	if shop == nil {
		return nil, errNilShop
	}
	if len(items) == 0 {
		return nil, errEmptyReorderItems
	}
	return GenerateNativeWholesaleReorderPDF(shop, items)
}

// GenerateCustomProcurementPDF generates a custom procurement list PDF in pure Go.
func GenerateCustomProcurementPDF(shop *model.Shop, title string, items []dto.ProcurementPDFItem) ([]byte, error) {
	if shop == nil {
		return nil, errNilShop
	}
	if len(items) == 0 {
		return nil, errEmptyProcurement
	}
	return GenerateNativeCustomProcurementPDF(shop, title, items)
}
