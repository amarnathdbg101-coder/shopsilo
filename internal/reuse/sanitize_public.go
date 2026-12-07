package reuse

import "strings"

// exactPrivateMerchantKeys lists normalized keys that must never be exposed on customer/public APIs.
var exactPrivateMerchantKeys = map[string]bool{
	"cost_price":            true,
	"costprice":             true,
	"cost":                  true,
	"cogs":                  true,
	"unit_profit":           true,
	"profit_margin_pct":     true,
	"profit":                true,
	"margin":                true,
	"markup":                true,
	"wholesale_price":       true,
	"wholesaleprice":        true,
	"purchase_price":        true,
	"kharid_price":          true,
	"buy_price":             true,
	"floor_price":           true,
	"floorprice":            true,
	"min_price":             true,
	"bottom_price":          true,
	"allow_bargain":         true,
	"is_bargain_allowed":    true,
	"supplier":              true,
	"supplier_name":         true,
	"supplier_phone":        true,
	"supplier_id":           true,
	"distributor":           true,
	"distributor_name":      true,
	"distributor_phone":     true,
	"vendor":                true,
	"vendor_name":           true,
	"vendor_phone":          true,
	"vendor_id":             true,
	"dealer":                true,
	"dealer_name":           true,
	"dealer_phone":          true,
	"dealer_id":             true,
	"wholesaler":            true,
	"wholesaler_name":       true,
	"wholesaler_phone":      true,
	"wholesaler_id":         true,
	"wholesaler_address":    true,
	"wholesaler_gstin":      true,
	"wholesaler_notes":      true,
	"reorder_point":         true,
	"reorder_qty":           true,
	"default_reorder_packs": true,
	"threshold":             true,
	"stock_alert_threshold": true,
	"low_stock_threshold":   true,
	"min_stock":             true,
	"barcode":               true,
	"sku":                   true,
	"internal_id":           true,
	"internal_code":         true,
	"storage_bin":           true,
}

// privateMerchantSubstrings catches dynamic variants such as "Wholesaler Name" or "dealer_contact".
var privateMerchantSubstrings = []string{
	"wholesaler",
	"supplier",
	"dealer",
	"vendor",
	"distributor",
	"cost_price",
	"floor_price",
	"purchase_price",
	"kharid",
	"unit_profit",
	"profit_margin",
	"reorder_",
}

// IsPrivateMerchantAttrKey reports whether a product attribute key belongs strictly to merchant/admin views.
func IsPrivateMerchantAttrKey(key string) bool {
	norm := strings.ToLower(strings.TrimSpace(key))
	if norm == "" {
		return false
	}
	if exactPrivateMerchantKeys[norm] {
		return true
	}
	snake := strings.NewReplacer(" ", "_", "-", "_").Replace(norm)
	if exactPrivateMerchantKeys[snake] {
		return true
	}
	for _, sub := range privateMerchantSubstrings {
		if strings.Contains(snake, sub) {
			return true
		}
	}
	return false
}

// SanitizePublicAttributes returns a shallow-copied map with all merchant-only keys removed.
// When isPricePublic is false, price/mrp/compare_price are also stripped and is_price_public is set to false.
func SanitizePublicAttributes(attrs map[string]interface{}, isPricePublic bool) map[string]interface{} {
	if attrs == nil {
		return nil
	}
	cleaned := make(map[string]interface{}, len(attrs))
	for k, v := range attrs {
		if IsPrivateMerchantAttrKey(k) {
			continue
		}
		if !isPricePublic {
			norm := strings.ToLower(strings.TrimSpace(k))
			if norm == "price" || norm == "compare_price" || norm == "mrp" {
				continue
			}
		}
		cleaned[k] = v
	}
	if !isPricePublic {
		cleaned["is_price_public"] = false
	}
	return cleaned
}
