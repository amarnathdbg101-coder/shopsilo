package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"shopMe/internal/handler/dto"
	"shopMe/internal/reuse/ai"
)

// ParseVoiceEntry processes compressed audio (or fallback transcript) into structured,
// PostgreSQL-enriched items for Mandi List, Inventory, Khata, or POS Billing.
// Enforces Zero-PII to external LLMs, SHA-256 deduplication caching, and strict fuzzy thresholds.
func (s *AIService) ParseVoiceEntry(
	ctx context.Context,
	ownerUserID string,
	req dto.VoiceEntryRequest,
) (*dto.VoiceEntryResponse, error) {
	module := strings.ToLower(strings.TrimSpace(req.Module))
	switch module {
	case "mandi", "inventory", "khata", "billing":
	default:
		return nil, fmt.Errorf("invalid module %q: must be mandi, inventory, khata, or billing", req.Module)
	}

	audioB64 := strings.TrimSpace(req.AudioBase64)
	transcript := strings.TrimSpace(req.Transcript)
	if audioB64 == "" && transcript == "" {
		return nil, errors.New("either audio_base64 or transcript is required")
	}

	// Resolve shop_id from authenticated owner
	shop, err := s.shopRepo.FindByUserID(ctx, ownerUserID)
	if err != nil || shop == nil {
		return nil, errors.New("shop not found for authenticated user")
	}
	shopID := shop.ID
	db := s.shopRepo.DB()

	// 1. Deduplication Cache (prevents accidental double API charges)
	cacheInput := audioB64
	if cacheInput == "" {
		cacheInput = transcript
	}
	cacheKey := fmt.Sprintf("voice_entry:%s:%s:%s", shopID, module, hashString(cacheInput))
	if cachedJSON, ok := getAICache(cacheKey); ok {
		var cachedResp dto.VoiceEntryResponse
		if json.Unmarshal([]byte(cachedJSON), &cachedResp) == nil {
			s.enrichVoiceResponseFromDB(ctx, db, shopID, &cachedResp)
			return &cachedResp, nil
		}
	}

	// 2. Always route through Gemini AI for maximum flexibility & Hinglish accuracy
	// (Deterministic local parser removed per requirement; SHA-256 cache prevents duplicate API calls).

	// 3. Fetch Zero-PII anonymized display names from PostgreSQL (never send phones/balances/GSTIN)
	prodNames, partyNames := s.fetchAnonymizedVoiceContext(ctx, db, shopID, module)

	// 4. Call Gemini Multimodal Audio (or Text) with Strict JSON Output
	mime := strings.TrimSpace(req.MimeType)
	if mime == "" {
		mime = "audio/mp4"
	}
	lang := "Hindi/Hinglish and English"
	if strings.EqualFold(strings.TrimSpace(req.Language), "en") {
		lang = "English and Hinglish"
	}

	prompt := buildVoiceEntryPrompt(module, lang, prodNames, partyNames, transcript)
	parts := []geminiPart{{Text: prompt}}
	if audioB64 != "" {
		parts = append(parts, geminiPart{
			InlineData: &geminiInlineData{
				MimeType: mime,
				Data:     audioB64,
			},
		})
	}

	payload := geminiPayload{
		Contents: []geminiContent{{Parts: parts}},
		GenerationConfig: geminiGenerationConfig{
			Temperature:      0.1,
			MaxOutputTokens:  1024,
			ResponseMimeType: "application/json",
		},
	}

	var rawReply string
	var usedModel string
	opts := ai.CallOptions{
		ExplicitKey:            req.ExplicitAPIKey,
		Timeout:                35 * time.Second,
		AllowExhaustedFallback: true,
	}
	err = s.gemini.GenerateContent(ctx, getGeminiModels(), payload, opts, func(respBody []byte) error {
		var parsedResp geminiCandidateResponse
		if uErr := json.Unmarshal(respBody, &parsedResp); uErr != nil {
			return fmt.Errorf("failed to parse gemini response: %w", uErr)
		}
		if len(parsedResp.Candidates) == 0 || len(parsedResp.Candidates[0].Content.Parts) == 0 {
			return errors.New("empty candidate response from gemini")
		}
		text := parsedResp.Candidates[0].Content.Parts[0].Text
		if text == "" {
			return errors.New("empty text response from gemini")
		}
		rawReply = text
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("voice AI processing failed: %w", err)
	}
	if usedModel == "" {
		usedModel = "gemini-flash"
	}

	cleanJSON := extractCleanJSON(rawReply)
	var aiOut struct {
		Transcript      string `json:"transcript"`
		PartyName       string `json:"party_name"`
		PartyPhone      string `json:"party_phone"`
		TransactionType string `json:"transaction_type"`
		TotalAmount     float64 `json:"total_amount"`
		Items           []struct {
			Name       string  `json:"name"`
			Spec       string  `json:"spec"`
			Qty        float64 `json:"qty"`
			Unit       string  `json:"unit"`
			Rate       float64 `json:"rate"`
			Total      float64 `json:"total"`
			Category   string  `json:"category"`
			Confidence string  `json:"confidence"`
		} `json:"items"`
	}
	if uErr := json.Unmarshal([]byte(cleanJSON), &aiOut); uErr != nil {
		zap.L().Warn("ParseVoiceEntry JSON unmarshal failed", zap.Error(uErr), zap.String("raw", rawReply))
		return nil, errors.New("could not parse structured items from voice recording")
	}

	resp := &dto.VoiceEntryResponse{
		Module:          module,
		UsedModel:       usedModel,
		Transcript:      strings.TrimSpace(aiOut.Transcript),
		PartyName:       strings.TrimSpace(aiOut.PartyName),
		PartyPhone:      strings.TrimSpace(aiOut.PartyPhone),
		TransactionType: strings.ToUpper(strings.TrimSpace(aiOut.TransactionType)),
		TotalAmount:     aiOut.TotalAmount,
		Items:           make([]dto.VoiceParsedItem, 0, len(aiOut.Items)),
	}

	for _, rawIt := range aiOut.Items {
		name := strings.TrimSpace(rawIt.Name)
		if name == "" {
			continue
		}
		it := dto.VoiceParsedItem{
			Name:       name,
			Spec:       strings.TrimSpace(rawIt.Spec),
			Qty:        rawIt.Qty,
			Unit:       rawIt.Unit,
			Rate:       rawIt.Rate,
			Total:      rawIt.Total,
			Category:   strings.TrimSpace(rawIt.Category),
			Confidence: strings.ToLower(strings.TrimSpace(rawIt.Confidence)),
		}
		ReconcileItemMath(&it)
		resp.Items = append(resp.Items, it)
	}

	// Cache pre-enrichment AI output so repeat calls never hit Gemini again
	if raw, mErr := json.Marshal(resp); mErr == nil {
		setAICache(cacheKey, string(raw), 5*time.Minute)
	}

	// 5. Enrich with PostgreSQL (fuzzy match, auto-rate, new-entity flags)
	s.enrichVoiceResponseFromDB(ctx, db, shopID, resp)

	// Recompute total if items exist and TotalAmount wasn't explicitly set
	if len(resp.Items) > 0 && resp.TotalAmount <= 0 {
		var sum float64
		for _, it := range resp.Items {
			sum += it.Total
		}
		resp.TotalAmount = math.Round(sum*100) / 100
	}

	return resp, nil
}

// fetchAnonymizedVoiceContext fetches ONLY display names (Zero PII) concurrently for better Gemini recognition.
func (s *AIService) fetchAnonymizedVoiceContext(
	ctx context.Context,
	db *pgxpool.Pool,
	shopID string,
	module string,
) ([]string, []string) {
	if db == nil {
		return nil, nil
	}

	var prodNames, partyNames []string
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		rows, err := db.Query(ctx,
			`SELECT name FROM products WHERE shop_id = $1 AND is_deleted = false ORDER BY updated_at DESC LIMIT 80`,
			shopID,
		)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil && strings.TrimSpace(n) != "" {
				prodNames = append(prodNames, strings.TrimSpace(n))
			}
		}
	}()

	if module == "mandi" || module == "khata" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			query := `SELECT name FROM wholesalers WHERE shop_id = $1 ORDER BY updated_at DESC LIMIT 40`
			if module == "khata" {
				query = `SELECT customer_name FROM customer_khata WHERE shop_id = $1 ORDER BY updated_at DESC LIMIT 60`
			}
			rows, err := db.Query(ctx, query, shopID)
			if err != nil {
				return
			}
			defer rows.Close()
			for rows.Next() {
				var n string
				if rows.Scan(&n) == nil && strings.TrimSpace(n) != "" {
					partyNames = append(partyNames, strings.TrimSpace(n))
				}
			}
		}()
	}

	wg.Wait()
	return prodNames, partyNames
}

// enrichVoiceResponseFromDB enriches parsed items & party names against PostgreSQL
// using strict similarity thresholds (>= 0.50 match, 0.30..0.49 suggestion, < 0.30 new entity).
func (s *AIService) enrichVoiceResponseFromDB(
	ctx context.Context,
	db *pgxpool.Pool,
	shopID string,
	resp *dto.VoiceEntryResponse,
) {
	if db == nil || resp == nil {
		return
	}

	// 1. Enrich Party Name (Wholesaler for Mandi, Customer for Khata)
	if resp.PartyName != "" && (resp.Module == "mandi" || resp.Module == "khata") {
		var matchedID, matchedName, matchedPhone string
		var sim float64
		var q string
		if resp.Module == "khata" {
			q = `SELECT id::text, customer_name, COALESCE(NULLIF(customer_mobile, ''), COALESCE(customer_phone, '')),
			            similarity(LOWER(customer_name), LOWER($2)) AS sim
			     FROM customer_khata WHERE shop_id = $1
			     ORDER BY sim DESC LIMIT 1`
		} else {
			q = `SELECT id::text, name, COALESCE(phone, ''),
			            similarity(LOWER(name), LOWER($2)) AS sim
			     FROM wholesalers WHERE shop_id = $1
			     ORDER BY sim DESC LIMIT 1`
		}
		if err := db.QueryRow(ctx, q, shopID, resp.PartyName).Scan(&matchedID, &matchedName, &matchedPhone, &sim); err == nil {
			if sim >= 0.50 {
				resp.MatchedPartyID = matchedID
				resp.PartyName = matchedName
				if resp.PartyPhone == "" {
					resp.PartyPhone = matchedPhone
				}
				resp.IsNewParty = false
			} else if sim >= 0.30 {
				resp.IsNewParty = true
				resp.SuggestedPartyName = matchedName
			} else {
				resp.IsNewParty = true
			}
		} else {
			resp.IsNewParty = true
		}
	}

	// 2. Enrich Each Item against `products` & `procurement_items` history
	for i := range resp.Items {
		it := &resp.Items[i]
		var prodID, prodName, prodUnit, prodCat string
		var sellPrice, costPrice float64
		var sim float64

		err := db.QueryRow(ctx,
			`SELECT id::text, name, COALESCE(unit, 'Pcs'), COALESCE(category, 'General Store'),
			        COALESCE(price, 0), COALESCE(cost_price, 0), similarity(LOWER(name), LOWER($2)) AS sim
			 FROM products
			 WHERE shop_id = $1 AND is_deleted = false
			 ORDER BY sim DESC LIMIT 1`,
			shopID, it.Name,
		).Scan(&prodID, &prodName, &prodUnit, &prodCat, &sellPrice, &costPrice, &sim)

		if err == nil && sim >= 0.50 {
			it.MatchedProductID = prodID
			it.MatchedProductName = prodName
			it.SellingPrice = sellPrice
			it.CostPrice = costPrice
			it.IsNewItem = false
			if it.Category == "" {
				it.Category = prodCat
			}
			if it.Unit == "" || it.Unit == "Pcs" {
				if strings.TrimSpace(prodUnit) != "" {
					it.Unit = NormalizeWholesaleUnit(prodUnit)
				}
			}
			// Auto-fill missing rate from catalog
			if it.Rate <= 0 {
				if resp.Module == "billing" && sellPrice > 0 {
					it.Rate = sellPrice
					it.RateSource = "catalog"
				} else if costPrice > 0 {
					it.Rate = costPrice
					it.RateSource = "catalog"
				} else if sellPrice > 0 && resp.Module == "inventory" {
					it.Rate = sellPrice
					it.RateSource = "catalog"
				}
			}
		} else {
			it.IsNewItem = true
			if err == nil && sim >= 0.30 {
				it.SuggestedProductName = prodName
			}
			// Fallback: check procurement_items history for last known rate
			if it.Rate <= 0 && (resp.Module == "mandi" || resp.Module == "inventory") {
				var histRate float64
				if hErr := db.QueryRow(ctx,
					`SELECT estimated_price FROM procurement_items
					 WHERE shop_id = $1 AND LOWER(name) = LOWER($2) AND estimated_price > 0
					 ORDER BY created_at DESC LIMIT 1`,
					shopID, it.Name,
				).Scan(&histRate); hErr == nil && histRate > 0 {
					it.Rate = histRate
					it.RateSource = "history"
				}
			}
		}

		ReconcileItemMath(it)
	}
}

func buildVoiceEntryPrompt(
	module string,
	lang string,
	prodNames []string,
	partyNames []string,
	transcriptFallback string,
) string {
	var sb strings.Builder
	sb.WriteString("You are an expert Indian retail, wholesale, boutique, cosmetics & service voice data-entry AI.\n")
	sb.WriteString(fmt.Sprintf("Target Module: %s\n", strings.ToUpper(module)))
	sb.WriteString(fmt.Sprintf("Spoken Language: %s (understand Indian accents, Hinglish numbers like dedh=1.5, dhai=2.5, paone do=1.75, ek darjan=12, sau=100, hazar=1000).\n\n", lang))
	sb.WriteString("CRITICAL EXTRACTION RULES (Follow strictly for 100%% accuracy across ALL shop types):\n")
	sb.WriteString("1. MEASUREMENTS/SIZES vs QUANTITY: Never confuse product size/measurement with quantity!\n")
	sb.WriteString("   - '75 cm inner' / '75 सेंटीमीटर इनर' -> name: 'Inner', spec: '75 cm', qty: 1, unit: 'Pcs'\n")
	sb.WriteString("   - '32 size jeans 5 piece' -> name: 'Jeans', spec: '32 Size', qty: 5, unit: 'Pcs'\n")
	sb.WriteString("   - 'Kurti XL Red 10 piece 350' -> name: 'Kurti', spec: 'XL • Red', qty: 10, unit: 'Pcs', rate: 350\n")
	sb.WriteString("   - '12 piece ka aaina' / '12 पीस का मेहंदी' -> name: 'Aaina' / 'Mehandi', qty: 12, unit: 'Pcs'\n")
	sb.WriteString("   - '500 ml shampoo 2 bottle' -> name: 'Shampoo', spec: '500 ml', qty: 2, unit: 'Bottle'\n")
	sb.WriteString("   - '75 meter kapda' -> name: 'Kapda', qty: 75, unit: 'Meter'\n")
	sb.WriteString("2. FLEXIBLE ATTRIBUTES -> Put Brand, Color, Shade, Size, Pack, Flavor, Material, or Service details in 'spec'.\n")
	sb.WriteString("3. KHATA: If user says 'jama', 'paid', 'vasool', 'received' -> transaction_type: 'PAYMENT'. Otherwise -> 'CREDIT'. Extract total_amount and party_name/party_phone.\n\n")
	sb.WriteString("Extract ALL spoken items accurately into strict JSON matching this exact schema:\n")
	sb.WriteString(`{
  "transcript": "clean verbatim transcript of what was spoken",
  "party_name": "wholesaler or customer name if mentioned, else empty string",
  "party_phone": "10-digit phone if spoken, else empty string",
  "transaction_type": "for khata: CREDIT (udhar/baki) or PAYMENT (jama/paid), else empty",
  "total_amount": 0,
  "items": [
    {
      "name": "clean product/service name without qty/unit/size/color",
      "spec": "size, color, brand, shade, pack or variant e.g. '75 cm', 'XL • Red', 'Lakme 02' if spoken, else empty",
      "qty": 1,
      "unit": "Pcs | Kg | g | L | ml | Pkt | Bags | Tins | Box | Bottle | Dozen | Meter | Pair | Set | Roll | Service",
      "rate": 0,
      "total": 0,
      "category": "guessed retail category e.g. Grocery, Apparel, Cosmetics, Dairy, Hardware, Services",
      "confidence": "high | medium | low"
    }
  ]
}
`)

	if len(prodNames) > 0 {
		sb.WriteString("\nKnown store products (prefer exact spelling if spoken item matches, otherwise keep spoken name for new items):\n")
		sb.WriteString(strings.Join(prodNames, ", "))
		sb.WriteString("\n")
	}
	if len(partyNames) > 0 {
		sb.WriteString("\nKnown party names (wholesalers/customers):\n")
		sb.WriteString(strings.Join(partyNames, ", "))
		sb.WriteString("\n")
	}
	if transcriptFallback != "" {
		sb.WriteString(fmt.Sprintf("\nSpoken text to parse: %q\n", transcriptFallback))
	}
	sb.WriteString("\nReturn ONLY valid JSON. Do not include markdown fences.")
	return sb.String()
}
