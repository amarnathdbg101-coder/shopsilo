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

	prompt := buildVoiceEntryPrompt(module, shop.Category, lang, prodNames, partyNames, transcript)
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
		SystemInstruction: &geminiSystemInstruction{
			Parts: []geminiPart{{Text: "You are an ultra-accurate Indian retail, wholesale, boutique, cosmetics & service voice data-entry parser. Handle live spoken self-corrections ('nahi nahi', 'sorry', 'matlab', 'cancel', 'hatao') by keeping ONLY the final corrected value, and fix obvious Hinglish speech-to-text phonetic typos. Always return strictly valid JSON matching response_schema."}},
		},
		Contents: []geminiContent{{Parts: parts}},
		GenerationConfig: geminiGenerationConfig{
			Temperature:      0.0,
			MaxOutputTokens:  8192,
			ResponseMimeType: "application/json",
			ResponseSchema:   voiceEntryResponseSchema(),
		},
	}

	var rawReply string
	var usedModel string
	opts := ai.CallOptions{
		ExplicitKey:            req.ExplicitAPIKey,
		Timeout:                90 * time.Second,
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
		zap.L().Warn("ParseVoiceEntry schema call failed, retrying without response_schema", zap.Error(err))
		payload.GenerationConfig.ResponseSchema = nil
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
	}
	if err != nil {
		zap.L().Error("ParseVoiceEntry failed", zap.Error(err))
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
			Name          string  `json:"name"`
			Spec          string  `json:"spec"`
			Qty           float64 `json:"qty"`
			Unit          string  `json:"unit"`
			Rate          float64 `json:"rate"`
			Total         float64 `json:"total"`
			CostPrice     float64 `json:"cost_price"`
			SellingPrice  float64 `json:"selling_price"`
			MRP           float64 `json:"mrp"`
			MinPrice      float64 `json:"min_price"`
			ProfitPercent float64 `json:"profit_percent"`
			Attributes    []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"attributes"`
			Category   string `json:"category"`
			Confidence string `json:"confidence"`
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
		attrs := make(map[string]string)
		for _, a := range rawIt.Attributes {
			k := strings.TrimSpace(a.Key)
			v := strings.TrimSpace(a.Value)
			if k != "" && v != "" {
				attrs[k] = v
			}
		}

		sell := rawIt.SellingPrice
		cost := rawIt.CostPrice
		profitPct := rawIt.ProfitPercent
		if cost > 0 && profitPct > 0 && sell <= 0 {
			sell = math.Round(cost*(1+profitPct/100)*100) / 100
		} else if cost > 0 && sell > 0 && profitPct <= 0 {
			profitPct = math.Round(((sell-cost)/cost)*1000) / 10
		}
		rate := rawIt.Rate
		if rate <= 0 && sell > 0 {
			rate = sell
		} else if sell <= 0 && rate > 0 && module == "inventory" {
			sell = rate
		}

		it := dto.VoiceParsedItem{
			Name:          name,
			Spec:          strings.TrimSpace(rawIt.Spec),
			Qty:           rawIt.Qty,
			Unit:          rawIt.Unit,
			Rate:          rate,
			Total:         rawIt.Total,
			CostPrice:     cost,
			SellingPrice:  sell,
			MRP:           rawIt.MRP,
			MinPrice:      rawIt.MinPrice,
			ProfitPercent: profitPct,
			Attributes:    attrs,
			Category:      strings.TrimSpace(rawIt.Category),
			Confidence:    strings.ToLower(strings.TrimSpace(rawIt.Confidence)),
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

	var wg sync.WaitGroup

	// 1. Enrich Party Name (Wholesaler for Mandi, Customer for Khata) concurrently
	if resp.PartyName != "" && (resp.Module == "mandi" || resp.Module == "khata") {
		wg.Add(1)
		go func() {
			defer wg.Done()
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
		}()
	}

	// 2. Enrich Each Item concurrently against `products` & `procurement_items` history
	for i := range resp.Items {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			it := &resp.Items[idx]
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
		}(i)
	}

	wg.Wait()
}

func voiceEntryResponseSchema() map[string]any {
	return map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"transcript": map[string]any{
				"type":        "STRING",
				"description": "Clean verbatim transcript of what was spoken.",
			},
			"party_name": map[string]any{
				"type":        "STRING",
				"description": "Wholesaler or customer name if mentioned, else empty string.",
			},
			"party_phone": map[string]any{
				"type":        "STRING",
				"description": "10-digit mobile number if spoken, else empty string.",
			},
			"transaction_type": map[string]any{
				"type":        "STRING",
				"description": "For khata: CREDIT (udhar/baki) or PAYMENT (jama/paid/received), else empty string.",
			},
			"total_amount": map[string]any{
				"type":        "NUMBER",
				"description": "Overall bill or khata amount in INR.",
			},
			"items": map[string]any{
				"type": "ARRAY",
				"items": map[string]any{
					"type": "OBJECT",
					"properties": map[string]any{
						"name": map[string]any{
							"type":        "STRING",
							"description": "Clean product or service name without qty, unit, size, or color.",
						},
						"spec": map[string]any{
							"type":        "STRING",
							"description": "Size, color, brand, shade, pack, or variant (e.g. '75 cm', 'XL • Red', 'Lakme 02'). Empty if none.",
						},
						"qty": map[string]any{
							"type":        "NUMBER",
							"description": "Numeric quantity (default 1 if only size/measurement is given like '75 cm inner').",
						},
						"unit": map[string]any{
							"type":        "STRING",
							"enum":        []string{"Pcs", "Kg", "g", "L", "ml", "Pkt", "Bags", "Tins", "Box", "Bottle", "Dozen", "Meter", "Pair", "Set", "Roll", "Service"},
							"description": "Normalized unit of count or measure.",
						},
						"rate": map[string]any{
							"type":        "NUMBER",
							"description": "Per-unit rate in INR (divide total by qty if composite like '10 pcs 500 rs').",
						},
						"total": map[string]any{
							"type":        "NUMBER",
							"description": "Line total in INR (qty * rate).",
						},
						"cost_price": map[string]any{
							"type":        "NUMBER",
							"description": "Purchase / kharid cost per unit in INR (for inventory).",
						},
						"selling_price": map[string]any{
							"type":        "NUMBER",
							"description": "Selling / bikri price per unit in INR (for inventory).",
						},
						"mrp": map[string]any{
							"type":        "NUMBER",
							"description": "Printed MRP per unit in INR if spoken.",
						},
						"min_price": map[string]any{
							"type":        "NUMBER",
							"description": "Minimum selling price below which not to sell ('isse kam me nahi dena').",
						},
						"profit_percent": map[string]any{
							"type":        "NUMBER",
							"description": "Desired profit percentage if spoken (e.g. '20 percent profit' -> 20).",
						},
						"attributes": map[string]any{
							"type":        "ARRAY",
							"description": "Flexible custom attributes like Color, Size, Brand, Material, Shade.",
							"items": map[string]any{
								"type": "OBJECT",
								"properties": map[string]any{
									"key":   map[string]any{"type": "STRING"},
									"value": map[string]any{"type": "STRING"},
								},
								"required": []string{"key", "value"},
							},
						},
						"category": map[string]any{
							"type":        "STRING",
							"description": "Retail category e.g. Grocery, Apparel, Cosmetics, Dairy, Hardware, Services.",
						},
						"confidence": map[string]any{
							"type": "STRING",
							"enum": []string{"high", "medium", "low"},
						},
					},
					"required": []string{"name", "spec", "qty", "unit", "rate", "total", "category", "confidence"},
				},
			},
		},
		"required": []string{"transcript", "party_name", "party_phone", "transaction_type", "total_amount", "items"},
	}
}

func buildVoiceEntryPrompt(
	module string,
	shopCategory string,
	lang string,
	prodNames []string,
	partyNames []string,
	transcriptFallback string,
) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Target Module: %s\n", strings.ToUpper(module)))
	if strings.TrimSpace(shopCategory) != "" {
		sb.WriteString(fmt.Sprintf("Shop Vertical / Business Type: %s\n", strings.TrimSpace(shopCategory)))
	}
	sb.WriteString(fmt.Sprintf("Spoken Language: %s (understand Indian accents, Hinglish numbers like aadha=0.5, paav=0.25, sawa=1.25, dedh=1.5, dhai=2.5, paone do=1.75, ek darjan=12, sau=100, hazar=1000).\n\n", lang))
	sb.WriteString("CRITICAL EXTRACTION RULES:\n")
	sb.WriteString("1. MEASUREMENTS/SIZES vs QUANTITY: Never confuse product size/measurement with quantity!\n")
	sb.WriteString("   - '75 cm inner' / '75 सेंटीमीटर इनर' -> name: 'Inner', spec: '75 cm', qty: 1, unit: 'Pcs'\n")
	sb.WriteString("   - '32 size jeans 5 piece' -> name: 'Jeans', spec: '32 Size', qty: 5, unit: 'Pcs'\n")
	sb.WriteString("   - 'Kurti XL Red 10 piece 350' -> name: 'Kurti', spec: 'XL • Red', qty: 10, unit: 'Pcs', rate: 350\n")
	sb.WriteString("   - '12 piece ka aaina' / '12 पीस का मेहंदी' -> name: 'Aaina' / 'Mehandi', qty: 12, unit: 'Pcs'\n")
	sb.WriteString("   - '50 biscuit 500 rupaye' -> name: 'Biscuit', qty: 50, unit: 'Pcs', rate: 10, total: 500\n")
	sb.WriteString("   - '75 meter kapda' -> name: 'Kapda', qty: 75, unit: 'Meter'\n")
	sb.WriteString("2. FLEXIBLE ATTRIBUTES: Put Brand, Color, Shade, Size, Pack, Flavor, Material, or Service details in 'spec' AND as key-value pairs in 'attributes' (e.g. Color=Red, Size=XL, Brand=Jockey).\n")
	sb.WriteString("3. INVENTORY PRICING: Extract 'cost_price' (kharid), 'selling_price' (bechna), 'mrp', 'min_price' (isse kam nahi dena), and 'profit_percent' (e.g. '20% profit').\n")
	sb.WriteString("4. KHATA: 'jama'/'paid'/'vasool'/'received' -> transaction_type: 'PAYMENT'. Otherwise -> 'CREDIT'.\n")
	sb.WriteString("4. SELF-CORRECTION & MISTAKE REMOVAL: Speakers often correct themselves mid-sentence. ALWAYS discard the mistaken part and keep ONLY the final corrected value!\n")
	sb.WriteString("   - '5 kilo aalu, nahi nahi 6 kilo aalu' -> ONLY 1 item: name: 'Aalu', qty: 6, unit: 'Kg' (ignore 5 kilo)\n")
	sb.WriteString("   - 'Kurti 300 rupaye, sorry 350' -> rate: 350\n")
	sb.WriteString("   - '2 maggi, cancel karo, 3 yippee' -> ONLY 'Yippee' qty: 3 (ignore maggi)\n")
	sb.WriteString("   - 'Ramesh 500 udhar, matlab 400' -> total_amount: 400\n")
	sb.WriteString("5. PHONETIC TYPO REPAIR: Fix minor speech-to-text spelling/phonetic errors using retail & shop-vertical context (e.g. 'inar' -> 'Inner', 'saalt' -> 'Salt').\n")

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
