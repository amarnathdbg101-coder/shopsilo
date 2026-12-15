package controller

import (
	"net/url"
	"shopMe/internal/reuse"
	"strconv"
	"strings"
)

// firstQuery returns the first non-empty query parameter value among keys.
func firstQuery(q url.Values, keys ...string) string {
	for _, k := range keys {
		if v := q.Get(k); v != "" {
			return v
		}
	}
	return ""
}

// parsePageLimit parses and bounds page (>= 1) and limit (defaultLimit..maxLimit).
func parsePageLimit(q url.Values, defaultLimit, maxLimit int) (int, int) {
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}

	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 {
		limit = defaultLimit
	} else if maxLimit > 0 && limit > maxLimit {
		limit = maxLimit
	}
	return page, limit
}

// parseOptionalGeo parses optional lat/lng/radius query params unless all_india is requested.
func parseOptionalGeo(q url.Values) (lat, lng, radiusKm *float64, err error) {
	radStr := firstQuery(q, "radius_km", "radius")
	isAllIndia := strings.EqualFold(q.Get("all_india"), "true") ||
		strings.EqualFold(radStr, "all") ||
		strings.EqualFold(radStr, "all_india") ||
		radStr == "0"
	if isAllIndia {
		return nil, nil, nil, nil
	}

	geo, err := reuse.ParseAndValidateGeoParams(q.Get("lat"), q.Get("lng"), radStr, 5.0, 0.5, 50.0)
	if err != nil {
		return nil, nil, nil, err
	}
	if geo.HasGeo {
		return geo.Lat, geo.Lng, geo.RadiusKm, nil
	}
	return nil, nil, nil, nil
}
