package services

import "testing"

func TestSanitizeAIProductTitle(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"Dove Daily Shine Shampoo - 340ml Bottle", "Dove Daily Shine Shampoo"},
		{"Fortune Kachi Ghani Mustard Oil - 1 Litre Pouch", "Fortune Kachi Ghani Mustard Oil"},
		{"Amul Butter 500g", "Amul Butter"},
		{"Dettol Antiseptic Liquid (200ml)", "Dettol Antiseptic Liquid"},
		{"Maggi Masala Noodles Pack of 4", "Maggi Masala Noodles"},
		{"Kashvi Banarasi Silk Saree - Rani Pink", "Kashvi Banarasi Silk Saree - Rani Pink"},
		{"boAt Bassheads 225 Wired Earphones", "boAt Bassheads 225 Wired Earphones"},
	}

	for _, tc := range cases {
		got := sanitizeAIProductTitle(tc.input)
		if got != tc.want {
			t.Errorf("sanitizeAIProductTitle(%q) = %q; want %q", tc.input, got, tc.want)
		}
	}
}
