// Package routes handle routing work.
package routes

import (
	"net/http"

	"shopMe/internal/app"
	"shopMe/internal/middleware"
	"shopMe/internal/reuse"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// RouteSetup configures all HTTP routes using components from the centralized Container.
func RouteSetup(c *app.Container) chi.Router {
	modc := c.Controllers.Moderation
	appvc := c.Controllers.AppVersion

	r := chi.NewRouter()

	// Global middlewares
	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(middleware.BotGuard)
	r.Use(middleware.BodySizeGuard(2 << 20))
	r.Use(chimw.Compress(5))
	r.Use(middleware.GlobalRateLimiter.Middleware())
	r.Use(middleware.BanGuard(c.Repos.Moderation))
	r.Use(chimw.Recoverer)
	r.Use(middleware.CORS)
	r.Use(middleware.Timezone)
	r.Use(middleware.SecurityHeaders)
	r.Use(middleware.IdempotencyGuard)

	// Production Health, Readiness & Liveness endpoints
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		if err := c.DB.Ping(r.Context()); err != nil {
			reuse.Error(w, http.StatusServiceUnavailable, "database ping failed")
			return
		}
		reuse.Success(w, "ShopMe API is healthy and operational", map[string]string{
			"status": "healthy",
		})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := c.DB.Ping(r.Context()); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"DOWN","details":{"postgres":"error"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"UP","details":{"postgres":"healthy"}}`))
	})
	r.Get("/livez", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"UP"}`))
	})

	// Centralized Feature Registry & Discovery endpoint
	r.Get("/features", c.Features.ServeHTTP)
	r.Get("/api/features", c.Features.ServeHTTP)
	r.Get("/api/v1/app/version-check", appvc.CheckVersion)
	r.Get("/downloads/{filename}", appvc.ServeDownloadAPK)

	// Public Grievance & Content Safety Report endpoint (IT Rules 2021 compliance)
	r.Post("/reports", modc.SubmitReport) // Both

	// Modular feature route groups
	registerAuthRoutes(r, c)
	registerPublicRoutes(r, c)
	registerMerchantRoutes(r, c)
	registerProtectedRoutes(r, c)
	registerAdminRoutes(r, c)

	return r
}

// RouteSetupWithDB initializes a new centralized Container and returns the configured router.
// Retained for backward compatibility.
func RouteSetupWithDB(db *pgxpool.Pool, logger *zap.Logger) chi.Router {
	return RouteSetup(app.NewContainer(db, logger))
}
