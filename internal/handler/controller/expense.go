// Package controller handles incoming HTTP requests.
package controller

import (
	"errors"
	"net/http"
	"time"

	"github.com/amarnathdbg101-coder/gox/httpx"

	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/repository"
	"shopMe/internal/handler/services"
	"shopMe/internal/middleware"
	"shopMe/internal/reuse"
)

type ExpenseController struct {
	service *services.ExpenseService
}

func NewExpenseController(service *services.ExpenseService) *ExpenseController {
	return &ExpenseController{
		service: service,
	}
}

// CreateExpense records a daily store expense (Protected - Shop)
func (c *ExpenseController) CreateExpense(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	input, err := httpx.BindAndValidateJSON[dto.CreateExpenseRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	exp, err := c.service.CreateExpense(r.Context(), claims.UserID, input)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Created(w, "Store expense recorded successfully", exp)
}

// ListExpenses lists store expenses for a month (Protected - Shop)
func (c *ExpenseController) ListExpenses(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	now := time.Now()
	year := httpx.QueryInt(r, "year", now.Year())
	month := httpx.QueryInt(r, "month", int(now.Month()))
	category := httpx.QueryString(r, "category", "")

	expenses, err := c.service.ListExpenses(r.Context(), claims.UserID, year, month, category)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Store expenses retrieved successfully", expenses)
}

// DeleteExpense removes an expense entry (Protected - Shop)
func (c *ExpenseController) DeleteExpense(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	expenseID := httpx.PathVar(r, "id")
	if expenseID == "" {
		reuse.Error(w, http.StatusBadRequest, "expense id is required")
		return
	}

	err := c.service.DeleteExpense(r.Context(), claims.UserID, expenseID)
	if err != nil {
		if errors.Is(err, services.ErrShopNotFound) {
			reuse.Error(w, http.StatusNotFound, "you have not registered a shop yet")
			return
		}
		if errors.Is(err, repository.ErrExpenseNotFound) {
			reuse.Error(w, http.StatusNotFound, "expense not found")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Store expense deleted successfully", nil)
}
