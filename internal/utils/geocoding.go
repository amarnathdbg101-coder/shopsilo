package utils

import (
	"strings"
)

// CityCoords maps normalized lowercase Indian cities/districts to centroid lat/lng.
var cityCoords = map[string][2]float64{
	"noida":         {28.5828, 77.3110},
	"greater noida": {28.4744, 77.5040},
	"delhi":         {28.6139, 77.2090},
	"new delhi":     {28.6139, 77.2090},
	"gurgaon":       {28.4595, 77.0266},
	"gurugram":      {28.4595, 77.0266},
	"ghaziabad":     {28.6692, 77.4538},
	"faridabad":     {28.4089, 77.3178},
	"darbhanga":     {26.1542, 85.8918},
	"patna":         {25.6126, 85.1444},
	"muzaffarpur":   {26.1209, 85.3647},
	"samastipur":    {25.8629, 85.7811},
	"madhubani":     {26.3533, 86.0718},
	"bhagalpur":     {25.2425, 86.9842},
	"gaya":          {24.7914, 85.0002},
	"mumbai":        {19.0760, 72.8777},
	"pune":          {18.5204, 73.8567},
	"bangalore":     {12.9716, 77.5946},
	"bengaluru":     {12.9716, 77.5946},
	"hyderabad":     {17.3850, 78.4867},
	"kolkata":       {22.5726, 88.3639},
	"chennai":       {13.0827, 80.2707},
	"jaipur":        {26.9124, 75.7873},
	"lucknow":       {26.8467, 80.9462},
	"kanpur":        {26.4499, 80.3319},
	"varanasi":      {25.3176, 82.9739},
	"ahmedabad":     {23.0225, 72.5714},
	"surat":         {21.1702, 72.8311},
	"chandigarh":    {30.7333, 76.7794},
	"indore":        {22.7196, 75.8577},
	"bhopal":        {23.2599, 77.4126},
	"ranchi":        {23.3441, 85.3096},
}

// ResolveCityCoordinates resolves latitude and longitude based on Indian city or pincode.
// O(1) direct map lookup fast-path with fallback to containment & regional pincodes.
func ResolveCityCoordinates(city, pincode string) (*float64, *float64) {
	c := strings.ToLower(strings.TrimSpace(city))

	// Fast-path: O(1) exact map lookup
	if c != "" {
		if coords, ok := cityCoords[c]; ok {
			lat, lng := coords[0], coords[1]
			return &lat, &lng
		}

		// Secondary pass: fuzzy containment lookup
		for cityName, coords := range cityCoords {
			if strings.Contains(c, cityName) || strings.Contains(cityName, c) {
				lat, lng := coords[0], coords[1]
				return &lat, &lng
			}
		}
	}

	p := strings.TrimSpace(pincode)
	if len(p) >= 3 {
		switch {
		case strings.HasPrefix(p, "11"): // Delhi
			lat, lng := 28.6139, 77.2090
			return &lat, &lng
		case strings.HasPrefix(p, "201"): // Noida / Ghaziabad
			lat, lng := 28.5828, 77.3110
			return &lat, &lng
		case strings.HasPrefix(p, "122"): // Gurgaon
			lat, lng := 28.4595, 77.0266
			return &lat, &lng
		case strings.HasPrefix(p, "846"): // Darbhanga
			lat, lng := 26.1542, 85.8918
			return &lat, &lng
		case strings.HasPrefix(p, "800"): // Patna
			lat, lng := 25.6126, 85.1444
			return &lat, &lng
		case strings.HasPrefix(p, "842"): // Muzaffarpur
			lat, lng := 26.1209, 85.3647
			return &lat, &lng
		case strings.HasPrefix(p, "848"): // Samastipur
			lat, lng := 25.8629, 85.7811
			return &lat, &lng
		case strings.HasPrefix(p, "847"): // Madhubani
			lat, lng := 26.3533, 86.0718
			return &lat, &lng
		case strings.HasPrefix(p, "812"): // Bhagalpur
			lat, lng := 25.2425, 86.9842
			return &lat, &lng
		case strings.HasPrefix(p, "823"): // Gaya
			lat, lng := 24.7914, 85.0002
			return &lat, &lng
		case strings.HasPrefix(p, "226"): // Lucknow
			lat, lng := 26.8467, 80.9462
			return &lat, &lng
		case strings.HasPrefix(p, "302"): // Jaipur
			lat, lng := 26.9124, 75.7873
			return &lat, &lng
		case strings.HasPrefix(p, "500"): // Hyderabad
			lat, lng := 17.3850, 78.4867
			return &lat, &lng
		case strings.HasPrefix(p, "700"): // Kolkata
			lat, lng := 22.5726, 88.3639
			return &lat, &lng
		case strings.HasPrefix(p, "600"): // Chennai
			lat, lng := 13.0827, 80.2707
			return &lat, &lng
		case strings.HasPrefix(p, "380"): // Ahmedabad
			lat, lng := 23.0225, 72.5714
			return &lat, &lng
		case strings.HasPrefix(p, "560"): // Bengaluru
			lat, lng := 12.9716, 77.5946
			return &lat, &lng
		case strings.HasPrefix(p, "400"): // Mumbai
			lat, lng := 19.0760, 72.8777
			return &lat, &lng
		}
	}

	return nil, nil
}
