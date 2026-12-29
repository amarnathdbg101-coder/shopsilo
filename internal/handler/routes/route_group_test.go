package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"shopMe/internal/app"
)

func TestRouteGroupPathValuesAndMiddleware(t *testing.T) {
	router := newRouteGroup()
	router.Route("/api", func(group *routeGroup) {
		group.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Route-Group", "api")
				next.ServeHTTP(w, r)
			})
		})
		group.Get("/shops/{shopID}", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(r.PathValue("shopID")))
		})
	})

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/shops/shop-123", nil)
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}
	if response.Body.String() != "shop-123" {
		t.Fatalf("expected path value %q, got %q", "shop-123", response.Body.String())
	}
	if response.Header().Get("X-Route-Group") != "api" {
		t.Fatal("expected group middleware to run")
	}
}

func TestRouteSetupRegistersRoutes(t *testing.T) {
	t.Setenv("PORT", "8080")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost/test")
	t.Setenv("JWT_SECRET", "test-secret")
	t.Setenv("R2_BUCKET", "test")
	t.Setenv("R2_ACCESS_KEY", "test")
	t.Setenv("R2_SECRET_KEY", "test")
	t.Setenv("R2_ENDPOINT", "https://example.test")

	handler := RouteSetup(&app.Container{
		Features:    app.NewFeatureRegistry(),
		Repos:       &app.Repositories{},
		Controllers: &app.Controllers{},
	})

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/livez", nil))

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}
}
