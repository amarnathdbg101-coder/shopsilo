package routes

import (
	"shopMe/internal/app"
	"shopMe/internal/middleware"

	"github.com/go-chi/chi/v5"
)

func registerAuthRoutes(r chi.Router, c *app.Container) {
	uc := c.Controllers.User

	// Public Auth routes (Rate limited to 15 attempts/min per IP to prevent brute force)
	r.Route("/auth", func(r chi.Router) {
		r.Use(middleware.AuthRateLimiter.Middleware())
		r.With(middleware.OTPRateLimiter.Middleware()).Post("/send-otp", uc.SendRegistrationOTP) // Both
		r.Post("/verify-otp", uc.VerifyRegistrationOTP)                                          // Both
		r.Post("/register", uc.Register)                                                         // Both
		r.Post("/login", uc.Login)                                                               // Both
		r.Post("/google", uc.GoogleLogin)                                                        // Both
		r.Post("/forgot-password", uc.ForgotPassword)                                            // Both
		r.Post("/forget-password", uc.ForgotPassword)                                            // Both
		r.Post("/reset-password", uc.ResetPassword)                                              // Both
		r.Post("/refresh", uc.RefreshToken)                                                      // Both
	})
}
