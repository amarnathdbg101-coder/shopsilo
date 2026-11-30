package reuse

import (
	"math"
	"net/http"
	"strconv"
	"strings"
)

const (
	// DefaultPaginationLimit is used when no default is specified or invalid.
	DefaultPaginationLimit = 20

	// MaxPaginationLimit bounds query limits to protect against DoS attacks.
	MaxPaginationLimit = 100

	// MaxSafePage prevents integer overflow in Offset calculation.
	MaxSafePage = math.MaxInt32 / MaxPaginationLimit
)

// PaginationParams contains validated pagination and sorting parameters.
type PaginationParams struct {
	Page    int
	Limit   int
	PerPage int
	OrderBy string
	Order   string
}

// Offset returns the SQL OFFSET value, safely handling page <= 1 and preventing int overflow.
func (p PaginationParams) Offset() int {
	if p.Page <= 1 {
		return 0
	}
	limit := p.Limit
	if limit <= 0 {
		limit = p.PerPage
	}
	if limit <= 0 {
		limit = DefaultPaginationLimit
	}

	page := p.Page
	if page > MaxSafePage {
		page = MaxSafePage
	}

	return (page - 1) * limit
}

// PaginationMeta contains standardized pagination metadata returned in API responses.
type PaginationMeta struct {
	CurrentPage  int   `json:"current_page"`
	PerPage      int   `json:"per_page"`
	TotalRecords int64 `json:"total_records"`
	Total        int64 `json:"total"`
	TotalPages   int   `json:"total_pages"`
	HasNext      bool  `json:"has_next"`
	HasPrev      bool  `json:"has_prev"`
	HasPrevious  bool  `json:"has_previous"`
}

// ParsePagination extracts, validates, and bounds pagination parameters from an HTTP request.
// Supports ?page=, ?limit=, ?per_page=, ?order_by=, and ?order= query params.
// Enforces DoS protection by capping limit at MaxPaginationLimit (100).
func ParsePagination(r *http.Request, defaultLimit int) PaginationParams {
	if defaultLimit <= 0 {
		defaultLimit = DefaultPaginationLimit
	} else if defaultLimit > MaxPaginationLimit {
		defaultLimit = MaxPaginationLimit
	}

	if r == nil || r.URL == nil {
		return PaginationParams{
			Page:    1,
			Limit:   defaultLimit,
			PerPage: defaultLimit,
			OrderBy: "created_at",
			Order:   "DESC",
		}
	}

	q := r.URL.Query()

	page := 1
	if pStr := q.Get("page"); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p > 0 {
			if p > MaxSafePage {
				page = MaxSafePage
			} else {
				page = p
			}
		}
	}

	limit := defaultLimit
	if lStr := q.Get("limit"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil && l > 0 {
			limit = l
		}
	} else if lStr := q.Get("per_page"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil && l > 0 {
			limit = l
		}
	}

	if limit > MaxPaginationLimit {
		limit = MaxPaginationLimit
	}

	// Validate sorting direction
	order := "DESC"
	if oStr := strings.ToUpper(strings.TrimSpace(q.Get("order"))); oStr == "ASC" {
		order = "ASC"
	}

	// Clean order_by field (alphanumeric, underscores, and single dot for SQL table aliases e.g. p.created_at)
	orderBy := "created_at"
	if obStr := strings.TrimSpace(q.Get("order_by")); obStr != "" {
		if isValidOrderColumn(obStr) {
			orderBy = obStr
		}
	}

	return PaginationParams{
		Page:    page,
		Limit:   limit,
		PerPage: limit,
		OrderBy: orderBy,
		Order:   order,
	}
}

// isValidOrderColumn ensures order_by contains only safe identifier characters (letters, numbers, underscore, and dot for SQL table aliases).
func isValidOrderColumn(col string) bool {
	if len(col) == 0 || len(col) > 64 {
		return false
	}
	dots := 0
	for i := 0; i < len(col); i++ {
		c := col[i]
		if c == '.' {
			dots++
			if dots > 1 || i == 0 || i == len(col)-1 { // Disallow leading, trailing, or multiple dots
				return false
			}
			continue
		}
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// BuildPaginationMeta constructs standardized pagination metadata (total, pages, has_next, etc.).
// Handles 0 total records cleanly (totalPages = 0 or 1, has_next/has_prev = false).
func BuildPaginationMeta(params PaginationParams, totalRecords int64) PaginationMeta {
	limit := params.Limit
	if limit <= 0 {
		limit = params.PerPage
	}
	if limit <= 0 {
		limit = DefaultPaginationLimit
	}

	if totalRecords < 0 {
		totalRecords = 0
	}

	totalPages := 0
	if totalRecords > 0 {
		totalPages = int((totalRecords + int64(limit) - 1) / int64(limit))
	}

	hasNext := false
	if totalPages > 0 && params.Page < totalPages {
		hasNext = true
	}

	hasPrev := params.Page > 1 && totalRecords > 0

	return PaginationMeta{
		CurrentPage:  params.Page,
		PerPage:      limit,
		TotalRecords: totalRecords,
		Total:        totalRecords,
		TotalPages:   totalPages,
		HasNext:      hasNext,
		HasPrev:      hasPrev,
		HasPrevious:  hasPrev,
	}
}
