package controller

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/services"
	"shopMe/internal/middleware"
	"shopMe/internal/reuse"
)

type AIController struct {
	aiService *services.AIService
}

func NewAIController(aiService *services.AIService) *AIController {
	return &AIController{aiService: aiService}
}

// ScanProduct processes product packaging photos to auto-fill title, brand, category, MRP, and unit.
func (c *AIController) ScanProduct(w http.ResponseWriter, r *http.Request) {
	var req dto.AIScanProductRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.ImageBase64 == "" {
		reuse.Error(w, http.StatusBadRequest, "image_base64 is required")
		return
	}

	resp, err := c.aiService.ScanProduct(r.Context(), req)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Product packet scanned successfully", resp)
}

// ScanMandiItem processes snapshots of empty shelves, low stock items, or cartons to generate wholesale procurement proposals.
func (c *AIController) ScanMandiItem(w http.ResponseWriter, r *http.Request) {
	var req dto.AIMandiScanRequest

	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(10 * 1024 * 1024); err == nil {
			file, header, fileErr := r.FormFile("image")
			if fileErr == nil {
				defer file.Close()
				imgBytes, _ := io.ReadAll(file)
				req.ImageBase64 = base64.StdEncoding.EncodeToString(imgBytes)
				req.MimeType = header.Header.Get("Content-Type")
			}
		}
	} else {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			reuse.Error(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}

	if req.ImageBase64 == "" {
		reuse.Error(w, http.StatusBadRequest, "image is required (as multipart form 'image' or json 'image_base64')")
		return
	}

	resp, err := c.aiService.ScanMandiItem(r.Context(), req)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Mandi sourcing items extracted successfully", resp)
}

// ParseVoiceEntry processes compressed Hinglish/English voice audio (or fallback transcript)
// into PostgreSQL-enriched draft entries for Mandi, Inventory, Khata, or Billing.
func (c *AIController) ParseVoiceEntry(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req dto.VoiceEntryRequest
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(25 * 1024 * 1024); err == nil {
			req.Module = r.FormValue("module")
			req.Transcript = r.FormValue("transcript")
			req.Language = r.FormValue("language")
			req.ExplicitAPIKey = r.FormValue("explicit_api_key")
			if file, header, fileErr := r.FormFile("audio"); fileErr == nil {
				defer file.Close()
				audioBytes, _ := io.ReadAll(file)
				req.AudioBase64 = base64.StdEncoding.EncodeToString(audioBytes)
				req.MimeType = header.Header.Get("Content-Type")
			}
		}
	} else {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			reuse.Error(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}

	if strings.TrimSpace(req.AudioBase64) == "" && strings.TrimSpace(req.Transcript) == "" {
		reuse.Error(w, http.StatusBadRequest, "audio or transcript is required")
		return
	}

	resp, err := c.aiService.ParseVoiceEntry(r.Context(), claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Voice entry parsed successfully", resp)
}
