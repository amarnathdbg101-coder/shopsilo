package controller

import (
	"errors"
	"net/http"
	"shopMe/internal/handler/repository"
	"shopMe/internal/handler/services"
	"shopMe/internal/reuse"
	"strings"
)

// writeServiceError maps domain/service sentinel errors to clean HTTP status codes centrally.
func writeServiceError(w http.ResponseWriter, err error, fallbackStatus int) {
	if err == nil {
		return
	}

	switch {
	case errors.Is(err, services.ErrUserNotFound),
		errors.Is(err, repository.ErrUserNotFound),
		strings.Contains(strings.ToLower(err.Error()), "user not found"):
		reuse.Error(w, http.StatusUnauthorized, "user account not found or session expired, please sign in again")

	case errors.Is(err, services.ErrInvalidCredentials),
		errors.Is(err, services.ErrInvalidResetToken),
		errors.Is(err, services.ErrInvalidOTP),
		errors.Is(err, services.ErrInvalidVerificationToken):
		reuse.Error(w, http.StatusUnauthorized, err.Error())

	case errors.Is(err, services.ErrAccountInactive),
		errors.Is(err, services.ErrRestrictedRegistration),
		errors.Is(err, services.ErrImageFlaggedBanned),
		errors.Is(err, services.ErrCustomerCannotLoginAsMerchant):
		reuse.Error(w, http.StatusForbidden, err.Error())

	case errors.Is(err, services.ErrShopNotFound),
		errors.Is(err, repository.ErrShopNotFound),
		errors.Is(err, services.ErrProductNotFound),
		errors.Is(err, services.ErrReservationNotFound),
		errors.Is(err, repository.ErrReservationNotFound),
		errors.Is(err, services.ErrTargetNotFound),
		errors.Is(err, services.ErrReviewNotFound):
		reuse.Error(w, http.StatusNotFound, err.Error())

	case errors.Is(err, services.ErrProductOutOfStock),
		errors.Is(err, repository.ErrInsufficientStock),
		errors.Is(err, services.ErrEmailTaken),
		errors.Is(err, services.ErrPhoneTaken),
		errors.Is(err, services.ErrSlugAlreadyTaken),
		errors.Is(err, services.ErrUserAlreadyHasShop),
		errors.Is(err, services.ErrTokenAlreadyUsed):
		reuse.Error(w, http.StatusConflict, err.Error())

	case errors.Is(err, services.ErrMaxActiveReservations),
		errors.Is(err, services.ErrOTPCooldown),
		errors.Is(err, services.ErrOTPHourlyLimitReached),
		errors.Is(err, services.ErrOTPMaxAttemptsExceeded):
		reuse.Error(w, http.StatusTooManyRequests, err.Error())

	case errors.Is(err, services.ErrShopClosed),
		errors.Is(err, services.ErrInvalidCategory),
		errors.Is(err, services.ErrShopRequired),
		errors.Is(err, services.ErrTooManyProductImages),
		errors.Is(err, services.ErrTooManyBannerImages),
		errors.Is(err, services.ErrInvalidVerificationCode),
		errors.Is(err, services.ErrPhoneVerificationMismatch),
		errors.Is(err, services.ErrOTPNotFoundOrExpired),
		errors.Is(err, services.ErrCreditLimitExceeded):
		reuse.Error(w, http.StatusBadRequest, err.Error())

	default:
		if fallbackStatus <= 0 {
			fallbackStatus = http.StatusBadRequest
		}
		reuse.Error(w, fallbackStatus, err.Error())
	}
}
