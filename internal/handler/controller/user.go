package controller

import (
	"errors"
	"net/http"
	"strings"

	"github.com/amarnathdbg101-coder/gox/httpx"
	"github.com/amarnathdbg101-coder/gox/pagex"

	"shopMe/internal/handler/dto"
	"shopMe/internal/handler/repository"
	"shopMe/internal/handler/services"
	"shopMe/internal/middleware"
	"shopMe/internal/reuse"
	"shopMe/internal/utils"
)

type UserController struct {
	service *services.UserService
}

func NewUserController(service *services.UserService) *UserController {
	return &UserController{
		service: service,
	}
}

func (c *UserController) SendRegistrationOTP(w http.ResponseWriter, r *http.Request) {
	input, err := httpx.BindJSON[dto.SendPhoneOTPRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if !middleware.ValidateHoneypot(input.Honeypot, middleware.ExtractIP(r)) {
		reuse.Error(w, http.StatusBadRequest, "invalid request submission")
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	res, err := c.service.SendRegistrationOTP(r.Context(), input)
	if err != nil {
		if errors.Is(err, services.ErrPhoneTaken) {
			reuse.Error(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, services.ErrOTPCooldown) || errors.Is(err, services.ErrOTPHourlyLimitReached) {
			reuse.Error(w, http.StatusTooManyRequests, err.Error())
			return
		}
		if errors.Is(err, utils.ErrInvalidPhoneNumber) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, res.Message, res)
}

func (c *UserController) VerifyRegistrationOTP(w http.ResponseWriter, r *http.Request) {
	input, err := httpx.BindJSON[dto.VerifyPhoneOTPRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	res, err := c.service.VerifyRegistrationOTP(r.Context(), input)
	if err != nil {
		if errors.Is(err, services.ErrOTPNotFoundOrExpired) ||
			errors.Is(err, services.ErrInvalidOTP) ||
			errors.Is(err, services.ErrOTPMaxAttemptsExceeded) ||
			errors.Is(err, utils.ErrInvalidPhoneNumber) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, res.Message, res)
}

func (c *UserController) Register(w http.ResponseWriter, r *http.Request) {
	input, err := httpx.BindJSON[dto.UserRegisterRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if !middleware.ValidateHoneypot(input.Honeypot, middleware.ExtractIP(r)) {
		reuse.Error(w, http.StatusBadRequest, "invalid request submission")
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	res, err := c.service.Register(r.Context(), input)
	if err != nil {
		if errors.Is(err, services.ErrEmailTaken) || errors.Is(err, services.ErrPhoneTaken) {
			reuse.Error(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, services.ErrInvalidVerificationToken) ||
			errors.Is(err, services.ErrPhoneVerificationMismatch) ||
			errors.Is(err, services.ErrTokenAlreadyUsed) ||
			errors.Is(err, utils.ErrInvalidPhoneNumber) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Created(w, "Registered successfully", res)
}

func (c *UserController) Login(w http.ResponseWriter, r *http.Request) {
	input, err := httpx.BindJSON[dto.UserLoginRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if !middleware.ValidateHoneypot(input.Honeypot, middleware.ExtractIP(r)) {
		reuse.Error(w, http.StatusBadRequest, "invalid request submission")
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	res, err := c.service.Login(r.Context(), input)
	if err != nil {
		if errors.Is(err, services.ErrInvalidCredentials) {
			reuse.Error(w, http.StatusUnauthorized, err.Error())
			return
		}
		if errors.Is(err, services.ErrAccountInactive) {
			reuse.Error(w, http.StatusForbidden, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Login successful", res)
}

func (c *UserController) GoogleLogin(w http.ResponseWriter, r *http.Request) {
	input, err := httpx.BindJSON[dto.GoogleLoginRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	res, err := c.service.GoogleLogin(r.Context(), input)
	if err != nil {
		if errors.Is(err, services.ErrAccountInactive) {
			reuse.Error(w, http.StatusForbidden, err.Error())
			return
		}
		if errors.Is(err, services.ErrPhoneTaken) {
			reuse.Error(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, services.ErrInvalidVerificationToken) ||
			errors.Is(err, services.ErrPhoneVerificationMismatch) ||
			errors.Is(err, services.ErrTokenAlreadyUsed) ||
			errors.Is(err, utils.ErrInvalidPhoneNumber) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if res.RequiresPhone {
		reuse.Success(w, "Phone verification required to complete Google registration", res)
		return
	}

	reuse.Success(w, "Google login successful", res)
}

func (c *UserController) RefreshToken(w http.ResponseWriter, r *http.Request) {
	input, err := httpx.BindJSON[dto.RefreshTokenRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	res, err := c.service.RefreshToken(r.Context(), input.RefreshToken)
	if err != nil {
		reuse.Error(w, http.StatusUnauthorized, err.Error())
		return
	}

	reuse.Success(w, "Token refreshed successfully", res)
}

func (c *UserController) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	input, err := httpx.BindJSON[dto.ForgotPasswordRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	res, err := c.service.ForgotPassword(r.Context(), input)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, res.Message, res)
}

func (c *UserController) ResetPassword(w http.ResponseWriter, r *http.Request) {
	input, err := httpx.BindJSON[dto.ResetPasswordRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	err = c.service.ResetPassword(r.Context(), input)
	if err != nil {
		if errors.Is(err, services.ErrInvalidResetToken) {
			reuse.Error(w, http.StatusBadRequest, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Password reset successfully. You can now log in with your new password.", nil)
}

func (c *UserController) GetProfile(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	res, err := c.service.GetProfile(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrUserNotFound) || errors.Is(err, repository.ErrUserNotFound) || strings.Contains(strings.ToLower(err.Error()), "user not found") {
			reuse.Error(w, http.StatusUnauthorized, "user account not found or session expired, please sign in again")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "User profile retrieved successfully", res)
}

func (c *UserController) GetBootstrapData(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	bootstrap, err := c.service.GetBootstrapData(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, services.ErrUserNotFound) || errors.Is(err, repository.ErrUserNotFound) || strings.Contains(strings.ToLower(err.Error()), "user not found") {
			reuse.Error(w, http.StatusUnauthorized, "user account not found or session expired, please sign in again")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Smart ETag check: if frontend's cached data version matches, return 304 Not Modified immediately (0ms DB roundtrip!)
	if reuse.CheckAndSetETag(w, r, bootstrap.DataVersion) {
		return
	}

	reuse.Success(w, "Bootstrap initial state retrieved successfully", bootstrap)
}

func (c *UserController) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || claims.UserID == "" {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	input, err := httpx.BindJSON[dto.UpdateUserProfileRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	res, err := c.service.UpdateProfile(r.Context(), claims.UserID, input)
	if err != nil {
		if errors.Is(err, services.ErrPhoneTaken) || errors.Is(err, repository.ErrDuplicatePhone) {
			reuse.Error(w, http.StatusConflict, "This mobile number is already linked to another account.")
			return
		}
		if errors.Is(err, services.ErrUserNotFound) || errors.Is(err, repository.ErrUserNotFound) || strings.Contains(strings.ToLower(err.Error()), "user not found") {
			reuse.Error(w, http.StatusUnauthorized, "user account not found or session expired, please sign in again")
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Profile updated successfully", res)
}

// AdminListUsers lists all users with role filter and search (Admin)
func (c *UserController) AdminListUsers(w http.ResponseWriter, r *http.Request) {
	role := httpx.QueryString(r, "role", "")
	search := httpx.QueryString(r, "q", "")
	p := pagex.Parse(r, 20, 100)

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	users, total, err := c.service.ListUsersForAdmin(r.Context(), role, search, p.Page, p.Limit)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "Admin users retrieved successfully", map[string]interface{}{
		"users": users,
		"total": total,
	})
}

// AdminUpdateUserStatus activates, suspends or changes role of a user (Admin)
func (c *UserController) AdminUpdateUserStatus(w http.ResponseWriter, r *http.Request) {
	userID := httpx.PathVar(r, "id")
	if userID == "" {
		reuse.Error(w, http.StatusBadRequest, "user id is required")
		return
	}

	input, err := httpx.BindJSON[dto.AdminUpdateUserStatusRequest](r, 1024*1024)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := reuse.ValidateStruct(&input); err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	user, err := c.service.UpdateUserStatusForAdmin(r.Context(), userID, input.IsActive, input.Role)
	if err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			reuse.Error(w, http.StatusNotFound, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "User updated successfully", user)
}

// AdminDeleteUser permanently removes a user account so they can re-register later (Admin)
func (c *UserController) AdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("id")
	if strings.TrimSpace(userID) == "" {
		reuse.Error(w, http.StatusBadRequest, "user id is required")
		return
	}

	claims := middleware.GetUserFromContext(r.Context())
	if claims != nil && claims.UserID == userID {
		reuse.Error(w, http.StatusBadRequest, "cannot delete your own admin account")
		return
	}

	if c.service == nil {
		reuse.Error(w, http.StatusBadRequest, "service uninitialized")
		return
	}

	if err := c.service.DeleteUserForAdmin(r.Context(), userID); err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			reuse.Error(w, http.StatusNotFound, err.Error())
			return
		}
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "User account removed successfully", map[string]string{
		"deleted_id": userID,
	})
}
