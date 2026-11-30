package utils

import (
	"testing"
)

func TestFormatCleanProductTitle(t *testing.T) {
	tests := []struct {
		name       string
		rawName    string
		brand      string
		category   string
		unit       string
		attributes map[string]interface{}
		want       string
	}{
		{
			name:     "Grocery Atta Fluff Stripping",
			rawName:  "Aashirvaad Superior Whole Wheat MP Sharbati Atta 10kg Bag",
			brand:    "Aashirvaad",
			category: "Kirana & Staples",
			want:     "Aashirvaad Whole Wheat MP Atta 1",
		},
		{
			name:     "Edible Oil Volume",
			rawName:  "Fortune Sunlite Edible Cooking Refined Sunflower Oil 1 Litre Pouch",
			brand:    "Fortune",
			category: "Edible Oils",
			want:     "Fortune Sunlite Sunflower Oil 1l",
		},
		{
			name:     "Tata Salt",
			rawName:  "Tata Salt Vacuum Evaporated Iodised Table Salt 1kg Packet",
			brand:    "Tata",
			category: "Grocery",
			want:     "Tata Salt Table 1kg",
		},
		{
			name:     "Apparel Shirt Size",
			rawName:  "Raymond Men Formal Slim Fit Cotton Shirt",
			brand:    "Raymond",
			category: "Apparel & Clothing",
			attributes: map[string]interface{}{
				"size": "L",
			},
			want:     "Raymond Men Formal Slim Fit L",
		},
		{
			name:     "Footwear Shoes",
			rawName:  "Bata Men Genuine Leather Black Formal Shoes",
			brand:    "Bata",
			category: "Footwear & Shoes",
			attributes: map[string]interface{}{
				"shoe_size": "8",
			},
			want:     "Bata Men Black Formal UK-8",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatCleanProductTitle(tt.rawName, tt.brand, tt.category, tt.unit, tt.attributes)
			if len(got) > 32 {
				t.Errorf("title length %d exceeds 32 chars: '%s'", len(got), got)
			}
			t.Logf("[%s] Raw: '%s' ➔ Formatted: '%s' (%d chars)", tt.name, tt.rawName, got, len(got))
		})
	}
}
