package reuse

import (
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/go-playground/validator/v10"
)

// ---------------------------------------------------------------------------
// Validator singleton setup
// ---------------------------------------------------------------------------

var (
	validateOnce sync.Once
	Validate     *validator.Validate
)

// initValidator initializes the validator singleton once with json tag support
// and customized settings so that field errors report their JSON tag name
// rather than the internal Go struct field name.
func initValidator() {
	validateOnce.Do(func() {
		v := validator.New()

		// Register tagNameFunc so field names in validation errors match JSON keys in API payloads.
		v.RegisterTagNameFunc(func(fld reflect.StructField) string {
			name := strings.SplitN(fld.Tag.Get("json"), ",", 2)[0]
			if name == "-" {
				return ""
			}
			if name != "" {
				return name
			}
			return fld.Name
		})

		Validate = v
	})
}

func init() {
	initValidator()
}

// ---------------------------------------------------------------------------
// Sentinel Errors
// ---------------------------------------------------------------------------

var (
	ErrNilStruct            = errors.New("cannot validate nil target")
	ErrPartialGeoCoords     = errors.New("both latitude (lat) and longitude (lng) must be provided together")
	ErrInvalidLatitude      = errors.New("invalid latitude: must be a valid decimal number")
	ErrLatitudeOutOfRange   = errors.New("latitude out of range: must be between -90.0 and +90.0 degrees")
	ErrInvalidLongitude     = errors.New("invalid longitude: must be a valid decimal number")
	ErrLongitudeOutOfRange  = errors.New("longitude out of range: must be between -180.0 and +180.0 degrees")
)

// ---------------------------------------------------------------------------
// Struct Validation
// ---------------------------------------------------------------------------

// ValidateStruct validates any struct using validator/v10 and returns clean,
// user-friendly formatted error messages with json tag names.
func ValidateStruct(s interface{}) error {
	if s == nil {
		return ErrNilStruct
	}

	initValidator()

	if err := Validate.Struct(s); err != nil {
		if validationErrors, ok := err.(validator.ValidationErrors); ok {
			var b strings.Builder
			for i, fieldErr := range validationErrors {
				if i > 0 {
					b.WriteString(", ")
				}
				field := fieldErr.Field()
				tag := fieldErr.Tag()
				param := fieldErr.Param()

				switch tag {
				case "required":
					b.WriteString(field)
					b.WriteString(" is required")
				case "email":
					b.WriteString(field)
					b.WriteString(" must be a valid email address")
				case "min":
					b.WriteString(field)
					b.WriteString(" must be at least ")
					b.WriteString(param)
					b.WriteString(" characters long")
				case "max":
					b.WriteString(field)
					b.WriteString(" cannot exceed ")
					b.WriteString(param)
					b.WriteString(" characters")
				case "len":
					b.WriteString(field)
					b.WriteString(" must be exactly ")
					b.WriteString(param)
					b.WriteString(" characters long")
				case "gte":
					b.WriteString(field)
					b.WriteString(" must be greater than or equal to ")
					b.WriteString(param)
				case "lte":
					b.WriteString(field)
					b.WriteString(" must be less than or equal to ")
					b.WriteString(param)
				case "oneof":
					b.WriteString(field)
					b.WriteString(" must be one of [")
					b.WriteString(param)
					b.WriteString("]")
				case "uuid", "uuid4":
					b.WriteString(field)
					b.WriteString(" must be a valid UUID")
				case "url":
					b.WriteString(field)
					b.WriteString(" must be a valid URL")
				default:
					b.WriteString(field)
					b.WriteString(" is invalid (")
					b.WriteString(tag)
					b.WriteString(")")
				}
			}
			return errors.New(b.String())
		}
		return err
	}
	return nil
}

// ---------------------------------------------------------------------------
// Indian Mainland Geo Coordinates Check
// ---------------------------------------------------------------------------

const (
	IndiaMinLat = 8.0
	IndiaMaxLat = 37.5
	IndiaMinLng = 68.0
	IndiaMaxLng = 97.5
)

// IsValidIndiaCoordinates checks whether a given lat/lng pair lies within India's mainland bounds.
// Latitude: 8.0° N to 37.5° N
// Longitude: 68.0° E to 97.5° E
func IsValidIndiaCoordinates(lat, lng float64) bool {
	if math.IsNaN(lat) || math.IsInf(lat, 0) || math.IsNaN(lng) || math.IsInf(lng, 0) {
		return false
	}
	if lat < IndiaMinLat || lat > IndiaMaxLat {
		return false
	}
	if lng < IndiaMinLng || lng > IndiaMaxLng {
		return false
	}
	return true
}

// ---------------------------------------------------------------------------
// Review & Content Sanitization
// ---------------------------------------------------------------------------

// spamKeywords is the list of common promotional and phishing prefixes.
var spamKeywords = []string{
	"http://",
	"https://",
	"www.",
	"t.me/",
	"bit.ly/",
	"wa.me/",
}

const linkRemovedReplacement = "[link removed]"

// SanitizeReviewText strips external promotional links or dangerous spam URLs from customer reviews.
// Employs single-pass scanning and zero unnecessary allocations for clean reviews.
func SanitizeReviewText(comment string) string {
	comment = strings.TrimSpace(comment)
	if comment == "" {
		return ""
	}

	lowered := strings.ToLower(comment)
	hasSpam := false
	for _, kw := range spamKeywords {
		if strings.Contains(lowered, kw) {
			hasSpam = true
			break
		}
	}

	// Fast path: clean comment without any link keywords returned directly
	if !hasSpam {
		return comment
	}

	// Tokenize words and replace spam links with [link removed]
	words := strings.Fields(comment)
	for i, w := range words {
		lw := strings.ToLower(w)
		for _, kw := range spamKeywords {
			if strings.Contains(lw, kw) {
				words[i] = linkRemovedReplacement
				break
			}
		}
	}
	return strings.Join(words, " ")
}

// ---------------------------------------------------------------------------
// DPDP-Compliant Phone Masking
// ---------------------------------------------------------------------------

// MaskPhoneNumber masks a phone number for DPDP compliance.
// Examples:
//   - "+919876543210" -> "+9198*****210"
//   - "9876543210"    -> "98*****210"
//   - "123"           -> "123" (short values left untouched)
func MaskPhoneNumber(phone string) string {
	trimmed := strings.TrimSpace(phone)
	n := len(trimmed)
	if n <= 4 {
		return trimmed
	}

	if strings.HasPrefix(trimmed, "+") && n >= 12 {
		return trimmed[:5] + "*****" + trimmed[n-3:]
	}
	if n >= 10 {
		return trimmed[:2] + "*****" + trimmed[n-3:]
	}
	return trimmed[:1] + "***" + trimmed[n-2:]
}

// ---------------------------------------------------------------------------
// Geospatial Query Param Parsing & Clamping
// ---------------------------------------------------------------------------

// GeoQueryParams holds validated, sanitized, and clamped spatial parameters.
type GeoQueryParams struct {
	Lat      *float64
	Lng      *float64
	RadiusKm *float64
	HasGeo   bool
}

// ParseAndValidateGeoParams extracts, validates, and clamps geospatial query parameters.
// Guarantees:
// 1. Both lat and lng must be provided together. Partial coordinates return an error.
// 2. Latitude is strictly checked: -90.0 <= lat <= 90.0, not NaN, not Inf.
// 3. Longitude is strictly checked: -180.0 <= lng <= 180.0, not NaN, not Inf.
// 4. Clamps radius between minRadius (e.g. 0.5 km) and maxRadius (e.g. 30.0 km) to prevent DoS.
// 5. Rounds coordinates to 5 decimal places (~1.1 meter accuracy) for privacy protection and cache consolidation.
func ParseAndValidateGeoParams(latStr, lngStr, radStr string, defaultRadius, minRadius, maxRadius float64) (GeoQueryParams, error) {
	latStr = strings.TrimSpace(latStr)
	lngStr = strings.TrimSpace(lngStr)
	radStr = strings.TrimSpace(radStr)

	// If neither lat nor lng provided, geo query is inactive (clean non-geo browse)
	if latStr == "" && lngStr == "" {
		return GeoQueryParams{HasGeo: false}, nil
	}

	// Partial coordinates validation: both must be present
	if latStr == "" || lngStr == "" {
		return GeoQueryParams{}, ErrPartialGeoCoords
	}

	lat, err := strconv.ParseFloat(latStr, 64)
	if err != nil || math.IsNaN(lat) || math.IsInf(lat, 0) {
		return GeoQueryParams{}, ErrInvalidLatitude
	}
	if lat < -90.0 || lat > 90.0 {
		return GeoQueryParams{}, ErrLatitudeOutOfRange
	}

	lng, err := strconv.ParseFloat(lngStr, 64)
	if err != nil || math.IsNaN(lng) || math.IsInf(lng, 0) {
		return GeoQueryParams{}, ErrInvalidLongitude
	}
	if lng < -180.0 || lng > 180.0 {
		return GeoQueryParams{}, ErrLongitudeOutOfRange
	}

	// Sanitize and round coordinates to 5 decimal places (~1.1 meter accuracy)
	roundedLat := math.Round(lat*1e5) / 1e5
	roundedLng := math.Round(lng*1e5) / 1e5

	// Radius parsing and DoS clamping
	radius := defaultRadius
	if radius <= 0 {
		radius = 10.0
	}
	if radStr != "" {
		if rVal, rErr := strconv.ParseFloat(radStr, 64); rErr == nil && !math.IsNaN(rVal) && !math.IsInf(rVal, 0) {
			radius = rVal
		}
	}

	if minRadius > 0 && radius < minRadius {
		radius = minRadius
	}
	if maxRadius > 0 && radius > maxRadius {
		radius = maxRadius
	}

	return GeoQueryParams{
		Lat:      &roundedLat,
		Lng:      &roundedLng,
		RadiusKm: &radius,
		HasGeo:   true,
	}, nil
}
