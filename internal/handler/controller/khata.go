// Package controller handles incoming HTTP requests.
package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/services"
	"shopMe/internal/middleware"
	"shopMe/internal/reuse"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"
)

type KhataController struct {
	service *services.KhataService
}

func NewKhataController(service *services.KhataService) *KhataController {
	return &KhataController{
		service: service,
	}
}

// RecordCredit gives udhar / adds credit to a customer's ledger (Protected - Shop)
func (c *KhataController) RecordCredit(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var input dto.RecordCreditTransactionRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(input.ClientTxID) == "" {
		input.ClientTxID = strings.TrimSpace(r.Header.Get("X-Idempotency-Key"))
	}

	tx, err := c.service.RecordCredit(r.Context(), claims.UserID, input)
	if err != nil {
		zap.L().Error("Khata RecordCredit failed", zap.Error(err), zap.String("mobile", input.CustomerMobile))
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Created(w, "Credit (udhar) recorded successfully in khata", tx)
}

// RecordPayment records customer payment settlement / jama (Protected - Shop)
func (c *KhataController) RecordPayment(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	customerMobile := strings.TrimSpace(chi.URLParam(r, "mobile"))
	if customerMobile == "" {
		reuse.Error(w, http.StatusBadRequest, "customer mobile is required")
		return
	}

	var input dto.RecordPaymentRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(input.ClientTxID) == "" {
		input.ClientTxID = strings.TrimSpace(r.Header.Get("X-Idempotency-Key"))
	}

	tx, err := c.service.RecordPayment(r.Context(), claims.UserID, customerMobile, input)
	if err != nil {
		zap.L().Error("Khata RecordPayment failed", zap.Error(err), zap.String("mobile", customerMobile))
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Payment (jama) recorded and balance settled successfully", tx)
}

// ListCustomers returns all khata accounts with balances (Protected - Shop)
func (c *KhataController) ListCustomers(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	search := r.URL.Query().Get("search")
	onlyWithBalance := r.URL.Query().Get("only_balance") == "true"
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	customers, err := c.service.ListCustomers(r.Context(), claims.UserID, search, onlyWithBalance, limit, offset)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Khata customers retrieved successfully", customers)
}

// GetCustomerHistory returns a customer's detailed passbook ledger (Protected - Shop)
func (c *KhataController) GetCustomerHistory(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	customerMobile := strings.TrimSpace(chi.URLParam(r, "mobile"))
	if customerMobile == "" {
		reuse.Error(w, http.StatusBadRequest, "customer mobile is required")
		return
	}

	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	history, err := c.service.GetCustomerHistory(r.Context(), claims.UserID, customerMobile, limit, offset)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		if errors.Is(err, services.ErrKhataCustomerNotFound) {
			reuse.Error(w, http.StatusNotFound, "khata customer account not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Customer khata passbook retrieved successfully", history)
}

// GetSummary returns total market udhar and customer count (Protected - Shop)
func (c *KhataController) GetSummary(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	summary, err := c.service.GetSummary(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Khata summary retrieved successfully", summary)
}

// GetPaymentReminder generates a WhatsApp Click-to-Chat reminder link for an udhar customer (Protected - Shop)
func (c *KhataController) GetPaymentReminder(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	customerMobile := strings.TrimSpace(chi.URLParam(r, "mobile"))
	if customerMobile == "" {
		reuse.Error(w, http.StatusBadRequest, "customer mobile is required")
		return
	}

	reminder, err := c.service.GeneratePaymentReminder(r.Context(), claims.UserID, customerMobile)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		if errors.Is(err, services.ErrKhataCustomerNotFound) {
			reuse.Error(w, http.StatusNotFound, "khata customer account not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "WhatsApp payment reminder generated successfully", reminder)
}

// UpdateCreditLimit updates the maximum allowed credit cap for a customer (Protected - Shop)
func (c *KhataController) UpdateCreditLimit(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	customerMobile := strings.TrimSpace(chi.URLParam(r, "mobile"))
	if customerMobile == "" {
		reuse.Error(w, http.StatusBadRequest, "customer mobile is required")
		return
	}

	var input dto.SetCreditLimitRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	err := c.service.UpdateCreditLimit(r.Context(), claims.UserID, customerMobile, input.CreditLimit)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		if errors.Is(err, services.ErrKhataCustomerNotFound) {
			reuse.Error(w, http.StatusNotFound, "khata customer account not found")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Customer credit limit updated successfully", map[string]interface{}{
		"customer_mobile": customerMobile,
		"credit_limit":    input.CreditLimit,
	})
}

// GetAgingReport calculates bad-debt aging brackets and overdue accounts (Protected - Shop)
func (c *KhataController) GetAgingReport(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	report, err := c.service.GetAgingReport(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Khata bad debt aging report generated successfully", report)
}

// DownloadStatementPDF downloads an itemized account statement PDF for a customer (Protected - Shop)
func (c *KhataController) DownloadStatementPDF(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	customerMobile := strings.TrimSpace(chi.URLParam(r, "mobile"))
	customerMobile = strings.TrimSuffix(customerMobile, ".pdf")
	if customerMobile == "" {
		reuse.Error(w, http.StatusBadRequest, "customer mobile is required")
		return
	}

	pdfBytes, err := c.service.GenerateStatementPDF(r.Context(), claims.UserID, customerMobile)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		if errors.Is(err, services.ErrKhataCustomerNotFound) {
			reuse.Error(w, http.StatusNotFound, "khata customer account not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=\"khata_statement_%s.pdf\"", customerMobile))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(pdfBytes)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdfBytes)
}

// GetStatementShare generates a WhatsApp passbook link with summary text (Protected - Shop)
func (c *KhataController) GetStatementShare(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	customerMobile := strings.TrimSpace(chi.URLParam(r, "mobile"))
	if customerMobile == "" {
		reuse.Error(w, http.StatusBadRequest, "customer mobile is required")
		return
	}

	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	baseURL := fmt.Sprintf("%s://%s", scheme, r.Host)

	res, err := c.service.GetStatementShareLink(r.Context(), claims.UserID, customerMobile, baseURL)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		if errors.Is(err, services.ErrKhataCustomerNotFound) {
			reuse.Error(w, http.StatusNotFound, "khata customer account not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "WhatsApp statement link generated successfully", res)
}

// RequestClosure initiates a dual-OTP closure request by the merchant (Protected - Shop)
func (c *KhataController) RequestClosure(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	khataID := strings.TrimSpace(chi.URLParam(r, "id"))
	if khataID == "" {
		reuse.Error(w, http.StatusBadRequest, "khata ID is required")
		return
	}

	res, err := c.service.RequestKhataClosureByMerchant(r.Context(), claims.UserID, khataID)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, res.Message, res)
}

// VerifyClosureOTP validates the 6-digit OTP entered by the merchant to finalize closure (Protected - Shop)
func (c *KhataController) VerifyClosureOTP(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	khataID := strings.TrimSpace(chi.URLParam(r, "id"))
	if khataID == "" {
		reuse.Error(w, http.StatusBadRequest, "khata ID is required")
		return
	}

	var input dto.VerifyKhataClosureOTPRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	err := c.service.VerifyKhataClosureOTPByMerchant(r.Context(), claims.UserID, khataID, input.OTP)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Khata successfully closed and moved to archive via mutual Dual-OTP verification", nil)
}

// ReverseTransaction records an official audit reversal for an erroneous transaction (Protected - Shop)
func (c *KhataController) ReverseTransaction(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	khataID := strings.TrimSpace(chi.URLParam(r, "id"))
	txID := strings.TrimSpace(chi.URLParam(r, "txId"))
	if khataID == "" || txID == "" {
		reuse.Error(w, http.StatusBadRequest, "khata ID and transaction ID are required")
		return
	}

	var input dto.ReverseTransactionRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	revTx, err := c.service.ReverseTransaction(r.Context(), claims.UserID, khataID, txID, input.Reason)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Created(w, "Galti sudhar entry (Reversal) successfully recorded", revTx)
}

// ResolveDispute resolves a customer's open dispute on a transaction (Protected - Shop)
func (c *KhataController) ResolveDispute(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	khataID := strings.TrimSpace(chi.URLParam(r, "id"))
	txID := strings.TrimSpace(chi.URLParam(r, "txId"))
	if khataID == "" || txID == "" {
		reuse.Error(w, http.StatusBadRequest, "khata ID and transaction ID are required")
		return
	}

	var input dto.ResolveDisputeRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	err := c.service.ResolveDispute(r.Context(), claims.UserID, khataID, txID, input.Action, input.Notes)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Dispute resolved successfully", nil)
}

// SetPromiseToPay sets an agreed repayment target date and installment amount (Protected - Shop)
func (c *KhataController) SetPromiseToPay(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	khataID := strings.TrimSpace(chi.URLParam(r, "id"))
	if khataID == "" {
		reuse.Error(w, http.StatusBadRequest, "khata ID is required")
		return
	}

	var input dto.SetPromiseToPayRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	err := c.service.SetPromiseToPay(r.Context(), claims.UserID, khataID, input)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Promise to pay target successfully updated", nil)
}

// GetCustomerTrustScore returns a customer's real-time credit score (Protected - Shop)
func (c *KhataController) GetCustomerTrustScore(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	mobile := strings.TrimSpace(chi.URLParam(r, "mobile"))
	if mobile == "" {
		reuse.Error(w, http.StatusBadRequest, "customer mobile is required")
		return
	}

	score, err := c.service.GetCustomerTrustScore(r.Context(), claims.UserID, mobile)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Customer trust score retrieved", score)
}

// DeleteCustomer removes a settled customer khata account if balance is 0 (Protected - Shop)
func (c *KhataController) DeleteCustomer(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	khataID := strings.TrimSpace(chi.URLParam(r, "khataId"))
	if khataID == "" {
		reuse.Error(w, http.StatusBadRequest, "khata id is required")
		return
	}

	force := r.URL.Query().Get("force") == "true"

	err := c.service.DeleteCustomer(r.Context(), claims.UserID, khataID, force)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		if errors.Is(err, services.ErrKhataCustomerNotFound) {
			reuse.Error(w, http.StatusNotFound, "khata account not found")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Customer khata account deleted successfully", nil)
}

// UpdateTransactionNotes updates the notes string on an entry (Protected - Shop)
func (c *KhataController) UpdateTransactionNotes(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	txID := strings.TrimSpace(chi.URLParam(r, "id"))
	if txID == "" {
		reuse.Error(w, http.StatusBadRequest, "transaction id is required")
		return
	}

	var input struct {
		Notes string `json:"notes"`
	}
	_ = json.NewDecoder(r.Body).Decode(&input)

	err := c.service.UpdateTransactionNotes(r.Context(), claims.UserID, txID, input.Notes)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Transaction notes updated successfully", nil)
}

// UpdateTransaction safely edits a khata credit/payment transaction (Protected - Shop)
func (c *KhataController) UpdateTransaction(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	khataID := strings.TrimSpace(chi.URLParam(r, "id"))
	txID := strings.TrimSpace(chi.URLParam(r, "txId"))
	if khataID == "" || txID == "" {
		reuse.Error(w, http.StatusBadRequest, "khata ID and transaction ID are required")
		return
	}

	var input dto.UpdateKhataTransactionRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	tx, err := c.service.UpdateTransaction(r.Context(), claims.UserID, khataID, txID, input)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		if strings.Contains(strings.ToLower(err.Error()), "authorization failed") || strings.Contains(strings.ToLower(err.Error()), "required") {
			reuse.Error(w, http.StatusUnauthorized, err.Error())
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Transaction entry updated and balance adjusted successfully", tx)
}

// DeleteTransaction soft-deletes a khata credit/payment transaction with audit tracking (Protected - Shop)
func (c *KhataController) DeleteTransaction(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	khataID := strings.TrimSpace(chi.URLParam(r, "id"))
	txID := strings.TrimSpace(chi.URLParam(r, "txId"))
	if khataID == "" || txID == "" {
		reuse.Error(w, http.StatusBadRequest, "khata ID and transaction ID are required")
		return
	}

	var input dto.DeleteKhataTransactionRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	tx, err := c.service.DeleteTransaction(r.Context(), claims.UserID, khataID, txID, input)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		if strings.Contains(strings.ToLower(err.Error()), "authorization failed") || strings.Contains(strings.ToLower(err.Error()), "required") {
			reuse.Error(w, http.StatusUnauthorized, err.Error())
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Transaction entry cancelled/deleted and balance recalculated successfully", tx)
}

// VerifyUPIPayment approves or rejects a customer-submitted UPI payment proof (Protected - Shop)
func (c *KhataController) VerifyUPIPayment(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	khataID := strings.TrimSpace(chi.URLParam(r, "id"))
	txID := strings.TrimSpace(chi.URLParam(r, "txId"))
	if khataID == "" || txID == "" {
		reuse.Error(w, http.StatusBadRequest, "khata ID and transaction ID are required")
		return
	}

	var input dto.VerifyUPIPaymentRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	tx, err := c.service.VerifyUPIPayment(r.Context(), claims.UserID, khataID, txID, input.Action, input.Notes)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "shop not found")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "UPI payment verification processed successfully", tx)
}
