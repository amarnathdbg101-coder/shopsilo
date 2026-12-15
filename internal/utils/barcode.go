package utils

import (
	"strings"
	"unicode"
)

// CleanBarcode removes non-printable characters, whitespace, scanner suffixes (\r, \n, \t).
// Fast-paths strings without control or space characters to avoid heap allocations.
func CleanBarcode(raw string) string {
	needsClean := false
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			needsClean = true
			break
		}
	}
	if !needsClean {
		return raw
	}

	var sb strings.Builder
	sb.Grow(len(raw))
	for _, r := range raw {
		if !unicode.IsControl(r) && !unicode.IsSpace(r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// IsNumericBarcode returns true if the string consists strictly of ASCII digits.
func IsNumericBarcode(code string) bool {
	if len(code) == 0 {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ValidateGS1Checksum verifies the standard Modulo-10 checksum for numeric barcodes (EAN-13, EAN-8, UPC-A, GTIN-14).
// If the barcode is alphanumeric (custom merchant SKU like "NIHAR-AMLA-200ML"), it returns true (valid SKU).
func ValidateGS1Checksum(barcode string) bool {
	clean := CleanBarcode(barcode)
	n := len(clean)

	// Non-numeric custom SKUs (e.g. NIHAR-AMLA-200ML) skip GS1 check
	if !IsNumericBarcode(clean) {
		return n >= 2 // Basic minimum length check
	}

	// Standard GS1 lengths: 8 (EAN-8), 12 (UPC-A), 13 (EAN-13), 14 (GTIN-14)
	if n != 8 && n != 12 && n != 13 && n != 14 {
		// Variable length barcode without standard checksum
		return n >= 3
	}

	// GS1 Modulo-10 Calculation:
	// From right to left (excluding check digit at index n-1):
	// odd positions from right get multiplier 3, even positions get multiplier 1.
	checkDigit := int(clean[n-1] - '0')
	sum := 0
	multiplier := 3

	for i := n - 2; i >= 0; i-- {
		digit := int(clean[i] - '0')
		sum += digit * multiplier
		if multiplier == 3 {
			multiplier = 1
		} else {
			multiplier = 3
		}
	}

	calculatedCheck := (10 - (sum % 10)) % 10
	return calculatedCheck == checkDigit
}

// GenerateBarcodeVariants generates canonical variations for resilient matching.
// Handles UPC-A (12 digits) <-> EAN-13 (13 digits with leading zero) interoperability,
// as well as lowercase/uppercase matching for alphanumeric SKUs.
func GenerateBarcodeVariants(raw string) []string {
	clean := CleanBarcode(raw)
	if clean == "" {
		return nil
	}

	seen := make(map[string]struct{}, 8)
	variants := make([]string, 0, 8)

	add := func(v string) {
		if v != "" {
			if _, ok := seen[v]; !ok {
				seen[v] = struct{}{}
				variants = append(variants, v)
			}
		}
	}

	// 1. Exact cleaned input
	add(clean)

	// 2. Numeric conversions vs alphanumeric case/separator permutations
	if IsNumericBarcode(clean) {
		if len(clean) == 12 {
			// UPC-A -> EAN-13 by prepending '0'
			add("0" + clean)
		} else if len(clean) == 13 && strings.HasPrefix(clean, "0") {
			// EAN-13 with leading zero -> UPC-A (12 digits)
			add(clean[1:])
		} else if len(clean) == 14 && strings.HasPrefix(clean, "00") {
			// GTIN-14 with double leading zero -> UPC-A
			add(clean[2:])
			add(clean[1:])
		}
		return variants
	}

	// Alphanumeric SKUs: Lowercase, Uppercase, and Hyphen/Underscore permutations
	add(strings.ToLower(clean))
	add(strings.ToUpper(clean))

	if strings.Contains(clean, "-") || strings.Contains(clean, "_") {
		stripped := strings.ReplaceAll(strings.ReplaceAll(clean, "-", ""), "_", "")
		add(stripped)
		add(strings.ToLower(stripped))
		add(strings.ToUpper(stripped))

		underscore := strings.ReplaceAll(clean, "-", "_")
		add(underscore)
		add(strings.ToLower(underscore))
		add(strings.ToUpper(underscore))

		hyphen := strings.ReplaceAll(clean, "_", "-")
		add(hyphen)
		add(strings.ToLower(hyphen))
		add(strings.ToUpper(hyphen))
	}

	return variants
}
