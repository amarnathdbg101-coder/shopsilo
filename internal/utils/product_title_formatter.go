// Package utils provides helper utilities for ShopSilo.
package utils

import (
	"regexp"
	"strings"
)

var (
	// Marketing fluff words to strip out for clean 1-line product titles
	fluffWordsRegex     = regexp.MustCompile(`(?i)\b(100%|pure|natural|organic|premium|superior|quality|best|fresh|iodised|homogenised|toned|double|refined|edible|cooking|instant|original|genuine|authentic|traditional|classic|special|extra|super|ultra|pack|packet|pouch|bottle|can|box|bag|sale|offer)\b`)
	multipleSpacesRegex = regexp.MustCompile(`\s+`)
)

// FormatCleanProductTitle formats product titles into a concise 3-part structure:
// [Brand] + [Short Product Name] + [Category-Aware Specifier]
// Capped at 32 characters max for 100% 1-line fit on POS screens and thermal receipts.
func FormatCleanProductTitle(rawName, brand, category, unit string, attributes map[string]interface{}) string {
	cleanName := strings.TrimSpace(rawName)
	if cleanName == "" {
		return ""
	}

	cleanBrand := strings.TrimSpace(brand)
	cleanCategory := strings.ToLower(strings.TrimSpace(category))
	cleanUnit := strings.ToLower(strings.TrimSpace(unit))

	// 1. Extract category-aware primary specifier
	specifier := extractCategorySpecifier(cleanName, cleanCategory, cleanUnit, attributes)

	// 2. Strip fluff words from raw name
	stripped := fluffWordsRegex.ReplaceAllString(cleanName, " ")
	stripped = multipleSpacesRegex.ReplaceAllString(stripped, " ")
	stripped = strings.TrimSpace(stripped)

	// If brand is present in title, ensure clean placement
	if cleanBrand != "" && !strings.Contains(strings.ToLower(stripped), strings.ToLower(cleanBrand)) {
		stripped = cleanBrand + " " + stripped
	}

	// Remove duplicate specifier text from middle if already appended at end
	if specifier != "" {
		specifierLower := strings.ToLower(specifier)
		words := strings.Fields(stripped)
		filteredWords := make([]string, 0, len(words))
		for _, w := range words {
			if strings.ToLower(w) != specifierLower && !strings.Contains(strings.ToLower(w), specifierLower) {
				filteredWords = append(filteredWords, w)
			}
		}
		stripped = strings.Join(filteredWords, " ")
		if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(stripped)), specifierLower) {
			stripped = strings.TrimSpace(stripped) + " " + specifier
		}
	}

	stripped = multipleSpacesRegex.ReplaceAllString(stripped, " ")
	stripped = strings.TrimSpace(stripped)

	// 3. Cap at 32 characters
	if len(stripped) > 32 {
		stripped = strings.TrimSpace(stripped[:32])
	}

	if stripped == "" {
		return cleanName
	}

	return stripped
}

func extractCategorySpecifier(rawName, category, unit string, attributes map[string]interface{}) string {
	// A. Check explicit attribute keys first
	if attributes != nil {
		if isApparelCategory(category) {
			if size, ok := attributes["size"].(string); ok && strings.TrimSpace(size) != "" {
				return strings.ToUpper(strings.TrimSpace(size))
			}
		}
		if isFootwearCategory(category) {
			if size, ok := attributes["shoe_size"].(string); ok && strings.TrimSpace(size) != "" {
				return "UK-" + strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(size)), "UK-")
			}
		}
		if isHardwareCategory(category) {
			if dim, ok := attributes["dimension"].(string); ok && strings.TrimSpace(dim) != "" {
				return strings.TrimSpace(dim)
			}
		}
		if isElectronicsCategory(category) {
			if storage, ok := attributes["storage"].(string); ok && strings.TrimSpace(storage) != "" {
				return strings.TrimSpace(storage)
			}
		}
		if isCosmeticsCategory(category) {
			if shade, ok := attributes["shade"].(string); ok && strings.TrimSpace(shade) != "" {
				return "Shade-" + strings.TrimPrefix(strings.TrimSpace(shade), "Shade-")
			}
		}
	}

	// B. Extract from title / unit using Regex
	// Weight (kg, g, gm)
	if m := regexp.MustCompile(`(?i)\b(\d+(?:\.\d+)?\s*(?:kg|g|gm|qtl))\b`).FindString(rawName); m != "" {
		return strings.ReplaceAll(strings.ToLower(m), " ", "")
	}
	// Volume (L, ml, ltr)
	if m := regexp.MustCompile(`(?i)\b(\d+(?:\.\d+)?\s*(?:l|ml|ltr|litre))\b`).FindString(rawName); m != "" {
		return strings.ReplaceAll(strings.ToLower(m), " ", "")
	}
	// Garment Size (S, M, L, XL, XXL, 38, 40, 42)
	if isApparelCategory(category) {
		if m := regexp.MustCompile(`(?i)\b(S|M|L|XL|XXL|38|40|42|44)\b`).FindString(rawName); m != "" {
			return strings.ToUpper(m)
		}
	}
	// Shoe Size (UK-7, UK-8, UK-9, 7, 8, 9, 10)
	if isFootwearCategory(category) {
		if m := regexp.MustCompile(`(?i)\b(UK-?\d+|\b\d{1,2}\b)\b`).FindString(rawName); m != "" {
			return "UK-" + strings.TrimPrefix(strings.ToUpper(m), "UK-")
		}
	}

	return ""
}

func isApparelCategory(cat string) bool {
	return strings.Contains(cat, "apparel") || strings.Contains(cat, "clothing") || strings.Contains(cat, "fashion") || strings.Contains(cat, "shirt") || strings.Contains(cat, "pant")
}

func isFootwearCategory(cat string) bool {
	return strings.Contains(cat, "footwear") || strings.Contains(cat, "shoes") || strings.Contains(cat, "sneakers")
}

func isHardwareCategory(cat string) bool {
	return strings.Contains(cat, "hardware") || strings.Contains(cat, "wire") || strings.Contains(cat, "tile") || strings.Contains(cat, "construction")
}

func isElectronicsCategory(cat string) bool {
	return strings.Contains(cat, "electronics") || strings.Contains(cat, "mobile") || strings.Contains(cat, "gadget")
}

func isCosmeticsCategory(cat string) bool {
	return strings.Contains(cat, "cosmetic") || strings.Contains(cat, "beauty") || strings.Contains(cat, "makeup")
}
