package services

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"shopMe/internal/handler/dto"
)

var (
	reMultiSep       = regexp.MustCompile(`[,;\n]+|\band\b|\baur\b|और`)
	reLeadingQtyUnit = regexp.MustCompile(`(?i)^\s*(\d+(?:\.\d+)?)\s*(pcs|pc|piece|pieces|kg|kgs|kilo|g|gm|gram|l|ltr|litre|ml|pkt|pkts|packet|packets|bag|bags|bori|tin|tins|box|boxes|carton|peti|dozen|darjan|bottle|bottles|pouch)?\s+(.+)$`)
	reTrailingRate   = regexp.MustCompile(`(?i)^(.+?)\s+(?:@|rs\.?|rupees?|₹)?\s*(\d+(?:\.\d+)?)\s*(?:/-|rs\.?|rupees?|rupaye)?\s*$`)
	reKhataSimple    = regexp.MustCompile(`(?i)^\s*([a-zA-Z\p{Devanagari}\s]{2,40}?)\s+(?:ka|ke|ki|ko|का|के|की|को)?\s*(?:rs\.?|₹)?\s*(\d+(?:\.\d+)?)\s*(?:rs\.?|rupees?|rupaye|/-)?\s*(udhar|udhaar|credit|baki|baaki|jama|paid|payment|received|वसूल|जमा|उधार)\s*$`)
	rePhoneExtract   = regexp.MustCompile(`\b([6-9]\d{9})\b`)
)

// NormalizeHinglishNumbers converts common spoken Hindi/Hinglish number phrases into digits.
func NormalizeHinglishNumbers(input string) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return s
	}

	replacements := []struct {
		pattern *regexp.Regexp
		repl    string
	}{
		{regexp.MustCompile(`(?i)\b(dedh|deedh|डेढ़)\b`), "1.5"},
		{regexp.MustCompile(`(?i)\b(dhai|dhaai|ढाई)\b`), "2.5"},
		{regexp.MustCompile(`(?i)\b(aadha|adha|आधा)\b`), "0.5"},
		{regexp.MustCompile(`(?i)\b(saade\s+teen|sade\s+teen)\b`), "3.5"},
		{regexp.MustCompile(`(?i)\b(saade\s+char|sade\s+char)\b`), "4.5"},
		{regexp.MustCompile(`(?i)\b(saade\s+paanch|sade\s+panch)\b`), "5.5"},
		{regexp.MustCompile(`(?i)\b(ek|एक)\s+(darjan|dozen|दर्जन)\b`), "12 Pcs"},
		{regexp.MustCompile(`(?i)\b(do|दो)\s+(darjan|dozen|दर्जन)\b`), "24 Pcs"},
		{regexp.MustCompile(`(?i)\b(ek|एक)\b`), "1"},
		{regexp.MustCompile(`(?i)\b(do|दो)\b`), "2"},
		{regexp.MustCompile(`(?i)\b(teen|तीन)\b`), "3"},
		{regexp.MustCompile(`(?i)\b(char|chaar|चार)\b`), "4"},
		{regexp.MustCompile(`(?i)\b(paanch|panch|पांच|पाँच)\b`), "5"},
		{regexp.MustCompile(`(?i)\b(chhah|chhe|छह)\b`), "6"},
		{regexp.MustCompile(`(?i)\b(saat|सात)\b`), "7"},
		{regexp.MustCompile(`(?i)\b(aath|आठ)\b`), "8"},
		{regexp.MustCompile(`(?i)\b(nau|नौ)\b`), "9"},
		{regexp.MustCompile(`(?i)\b(das|दस)\b`), "10"},
	}

	for _, r := range replacements {
		s = r.pattern.ReplaceAllString(s, r.repl)
	}
	return s
}

// NormalizeWholesaleUnit maps spoken unit variations to clean retail/mandi units.
func NormalizeWholesaleUnit(raw string) string {
	u := strings.ToLower(strings.TrimSpace(raw))
	switch u {
	case "", "pc", "pcs", "piece", "pieces", "nag", "पीस":
		return "Pcs"
	case "kg", "kgs", "kilo", "kilos", "किलो":
		return "Kg"
	case "g", "gm", "gms", "gram", "grams", "ग्राम":
		return "g"
	case "l", "ltr", "ltrs", "litre", "litres", "liter", "लीटर":
		return "L"
	case "ml":
		return "ml"
	case "pkt", "pkts", "packet", "packets", "पैकेट":
		return "Pkt"
	case "bag", "bags", "bori", "boriyan", "बोरी":
		return "Bags"
	case "tin", "tins", "टीना", "टिन":
		return "Tins"
	case "box", "boxes", "peti", "carton", "cartons", "पेटी", "बॉक्स":
		return "Box"
	case "bottle", "bottles", "बोतल":
		return "Bottle"
	case "pouch", "pouches":
		return "Pouch"
	case "dozen", "darjan", "दर्जन":
		return "Dozen"
	case "meter", "mtr", "mtrs", "metre", "मीटर":
		return "Meter"
	case "pair", "pairs", "jodi", "जोड़ी":
		return "Pair"
	case "set", "sets", "सेट":
		return "Set"
	case "roll", "rolls", "रोल":
		return "Roll"
	case "service", "services", "सर्विस":
		return "Service"
	default:
		return strings.ToUpper(u[:1]) + u[1:]
	}
}

// ReconcileItemMath validates and repairs Qty, Rate, and Total for an extracted item.
func ReconcileItemMath(it *dto.VoiceParsedItem) {
	if it.Qty <= 0 {
		it.Qty = 1
	}
	it.Unit = NormalizeWholesaleUnit(it.Unit)

	if it.Rate > 0 && it.Total <= 0 {
		it.Total = math.Round(it.Qty*it.Rate*100) / 100
		it.MathVerified = true
	} else if it.Total > 0 && it.Rate <= 0 {
		it.Rate = math.Round((it.Total/it.Qty)*100) / 100
		it.MathVerified = true
	} else if it.Rate > 0 && it.Total > 0 {
		expected := it.Qty * it.Rate
		// Allow 2% rounding tolerance
		if math.Abs(expected-it.Total) <= math.Max(1.0, expected*0.02) {
			it.MathVerified = true
		} else {
			it.MathVerified = false
			if it.Confidence == "high" || it.Confidence == "" {
				it.Confidence = "medium"
			}
		}
	} else {
		it.MathVerified = true
	}

	if it.Rate > 0 && it.RateSource == "" {
		it.RateSource = "spoken"
	} else if it.Rate <= 0 && it.RateSource == "" {
		it.RateSource = "none"
	}
	if it.Confidence == "" {
		it.Confidence = "high"
	}
}

// TryDeterministicVoiceParse handles simple text/transcript commands in Go at zero LLM cost.
// Returns (response, true) only when parsing is unambiguous and high-confidence.
func TryDeterministicVoiceParse(module, rawTranscript string) (*dto.VoiceEntryResponse, bool) {
	cleaned := NormalizeHinglishNumbers(rawTranscript)
	if cleaned == "" {
		return nil, false
	}

	phoneMatch := rePhoneExtract.FindStringSubmatch(cleaned)
	extractedPhone := ""
	if len(phoneMatch) > 1 {
		extractedPhone = phoneMatch[1]
	}

	// 1. Khata single-entry fast path: "Ramesh 500 udhar" or "Suresh 200 jama"
	if module == "khata" {
		if m := reKhataSimple.FindStringSubmatch(cleaned); len(m) == 4 {
			party := strings.TrimSpace(m[1])
			amt, err := strconv.ParseFloat(m[2], 64)
			kw := strings.ToLower(strings.TrimSpace(m[3]))
			if err == nil && amt > 0 && party != "" {
				txType := "CREDIT"
				if kw == "jama" || kw == "paid" || kw == "payment" || kw == "received" || kw == "जमा" || kw == "वसूल" {
					txType = "PAYMENT"
				}
				return &dto.VoiceEntryResponse{
					Module:          "khata",
					UsedModel:       "deterministic_parser",
					Transcript:      rawTranscript,
					PartyName:       party,
					PartyPhone:      extractedPhone,
					TransactionType: txType,
					TotalAmount:     amt,
					Items:           []dto.VoiceParsedItem{},
				}, true
			}
		}
		return nil, false
	}

	// 2. Simple comma/line separated item list: "2 tata salt 28, 5 amul milk 27"
	chunks := reMultiSep.Split(cleaned, -1)
	if len(chunks) == 0 {
		return nil, false
	}

	var items []dto.VoiceParsedItem
	for _, chunk := range chunks {
		c := strings.TrimSpace(chunk)
		if c == "" {
			continue
		}
		m := reLeadingQtyUnit.FindStringSubmatch(c)
		if len(m) != 4 {
			// Complex sentence -> let Gemini handle it for high accuracy
			return nil, false
		}
		qty, err := strconv.ParseFloat(m[1], 64)
		if err != nil || qty <= 0 {
			return nil, false
		}
		unit := NormalizeWholesaleUnit(m[2])
		rest := strings.TrimSpace(m[3])

		var rate float64
		name := rest
		if rm := reTrailingRate.FindStringSubmatch(rest); len(rm) == 3 {
			if parsedRate, rErr := strconv.ParseFloat(rm[2], 64); rErr == nil && parsedRate > 0 {
				name = strings.TrimSpace(rm[1])
				rate = parsedRate
			}
		}

		// If the remaining name has too many words (>5), likely a conversational sentence -> delegate to Gemini
		if len(strings.Fields(name)) > 5 || name == "" {
			return nil, false
		}

		it := dto.VoiceParsedItem{
			Name:       name,
			Qty:        qty,
			Unit:       unit,
			Rate:       rate,
			RateSource: "spoken",
			Confidence: "high",
		}
		if rate <= 0 {
			it.RateSource = "none"
		}
		ReconcileItemMath(&it)
		items = append(items, it)
	}

	if len(items) == 0 {
		return nil, false
	}

	var totalAmt float64
	for _, it := range items {
		totalAmt += it.Total
	}

	return &dto.VoiceEntryResponse{
		Module:      module,
		UsedModel:   "deterministic_parser",
		Transcript:  rawTranscript,
		PartyPhone:  extractedPhone,
		TotalAmount: math.Round(totalAmt*100) / 100,
		Items:       items,
	}, true
}
