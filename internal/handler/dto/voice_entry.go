package dto

// VoiceEntryRequest carries compressed audio (or fallback transcript) for multi-module voice auto-fill.
// Supports Mandi List, Inventory, Khata, and POS Billing.
type VoiceEntryRequest struct {
	Module         string `json:"module"`           // "mandi" | "inventory" | "khata" | "billing"
	AudioBase64    string `json:"audio_base64"`     // Compressed AAC/Opus/M4A/WAV audio bytes in base64
	MimeType       string `json:"mime_type"`        // e.g., "audio/mp4", "audio/aac", "audio/ogg", "audio/wav"
	Transcript     string `json:"transcript"`       // Optional text/on-device transcript fallback
	Language       string `json:"language"`         // "hi" | "en"
	ExplicitAPIKey string `json:"explicit_api_key"` // Optional user-supplied Gemini key
}

// VoiceParsedItem represents a single structured line item extracted from voice and enriched via PostgreSQL.
type VoiceParsedItem struct {
	Name                 string            `json:"name"`
	Spec                 string            `json:"spec"` // Size / Color / Brand / Variant (e.g., "XL • Red")
	Qty                  float64           `json:"qty"`
	Unit                 string            `json:"unit"`
	Rate                 float64           `json:"rate"`
	Total                float64           `json:"total"`
	RateSource           string            `json:"rate_source"` // "spoken" | "history" | "catalog" | "none"
	Category             string            `json:"category"`
	MatchedProductID     string            `json:"matched_product_id,omitempty"`
	MatchedProductName   string            `json:"matched_product_name,omitempty"`
	SellingPrice         float64           `json:"selling_price,omitempty"`
	CostPrice            float64           `json:"cost_price,omitempty"`
	MRP                  float64           `json:"mrp,omitempty"`
	MinPrice             float64           `json:"min_price,omitempty"`
	ProfitPercent        float64           `json:"profit_percent,omitempty"`
	Attributes           map[string]string `json:"attributes,omitempty"`
	IsNewItem            bool              `json:"is_new_item"`
	SuggestedProductName string            `json:"suggested_product_name,omitempty"` // "Did you mean?" for 0.30..0.49 similarity
	Confidence           string            `json:"confidence"`                       // "high" | "medium" | "low"
	MathVerified         bool              `json:"math_verified"`
}

// VoiceEntryResponse is the enriched, review-ready payload returned to Flutter for 1-tap confirmation.
type VoiceEntryResponse struct {
	Module             string            `json:"module"`
	UsedModel          string            `json:"used_model"` // "deterministic_parser" | "gemini-..."
	Transcript         string            `json:"transcript"`
	PartyName          string            `json:"party_name,omitempty"` // Wholesaler (Mandi) or Customer (Khata)
	MatchedPartyID     string            `json:"matched_party_id,omitempty"`
	PartyPhone         string            `json:"party_phone,omitempty"`
	IsNewParty         bool              `json:"is_new_party"`
	SuggestedPartyName string            `json:"suggested_party_name,omitempty"`
	TransactionType    string            `json:"transaction_type,omitempty"` // For Khata: "CREDIT" | "PAYMENT"
	TotalAmount        float64           `json:"total_amount"`
	Items              []VoiceParsedItem `json:"items"`
	Warnings           []string          `json:"warnings,omitempty"`
}
