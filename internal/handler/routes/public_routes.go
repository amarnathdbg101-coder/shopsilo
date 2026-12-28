package routes

import (
	"shopMe/internal/app"
	"shopMe/internal/middleware"
	"shopMe/internal/utils"

	"github.com/go-chi/chi/v5"
)

func registerPublicRoutes(r chi.Router, c *app.Container) {
	cfg, err := utils.MustLoad()
	if err != nil {
		panic(err)
	}

	sc := c.Controllers.Shop
	catc := c.Controllers.Category
	pc := c.Controllers.Product
	upc := c.Controllers.Upload
	resc := c.Controllers.Reservation
	revc := c.Controllers.Review
	invc := c.Controllers.Inventory
	custKhatac := c.Controllers.CustomerKhata
	loyc := c.Controllers.Loyalty
	telc := c.Controllers.Telemetry
	posc := c.Controllers.POS
	wsc := c.Controllers.WebSocket
	locationc := c.Controllers.Location
	scanc := c.Controllers.ScanAndGo

	// Public Browsing routes (customers & visitors)
	r.Group(func(r chi.Router) {
		r.Get("/sitemap.xml", sc.GenerateDynamicSitemapXML)                  // Search Engine Crawlers Dynamic XML Sitemap
		r.Get("/catalog/home-feed", sc.GetHomeFeed)                          // Customer
		r.Get("/home-feed", sc.GetHomeFeed)                                  // Customer
		r.Get("/categories", catc.List)                                      // Both
		r.Get("/shops", sc.List)                                             // Customer
		r.Get("/shops/{id}", sc.GetByID)                                     // Customer
		r.Get("/shops/slug/{slug}", sc.GetBySlug)                            // Customer
		r.Get("/shops/{slug}/qr", sc.GetShopQR)                              // Customer
		r.Get("/shops/{slug}/standee.pdf", sc.GetShopStandeePDF)             // Customer Printable Standee
		r.Get("/shops/{slug}/products", pc.ListByShop)                       // Customer
		r.Get("/shops/{slug}/live", wsc.ServePublicStorefrontWebSocket)      // Real-Time Storefront Live Channel
		r.Get("/shops/{slug}/reviews", revc.List)                            // Customer
		r.Get("/shops/{slug}/offers", loyc.ListOffers)                       // Customer
		r.Get("/offers", loyc.ListAllOffers)                                 // Customer
		r.Get("/deals", loyc.ListAllOffers)                                  // Customer
		r.Get("/products/search/suggestions", pc.GetSearchSuggestions)       // Fast Autocomplete Suggestions
		r.Get("/products/nearby", pc.FindNearby)                             // Customer
		r.Get("/products", pc.List)                                          // Customer
		r.Get("/products/{id}", pc.GetByID)                                  // Customer
		r.Get("/products/slug/{slug}", pc.GetBySlug)                         // Customer
		r.Get("/products/{productId}/variants", locationc.GetPublicVariants) // Public Customer Variants (Size/Color/Shades)
		r.Get("/products/scan/{code}", loyc.ScanProduct)                     // Customer
		r.Post("/products/{id}/notify-me", invc.SubscribeStockAlert)         // Customer
		r.Get("/receipts/{bill_number}", posc.ViewPublicReceiptPDF)          // Customer
		r.Get("/app/version/android", sc.GetAndroidAppVersion)               // App Auto-Updater
		r.Get("/app/version/windows", sc.GetWindowsAppVersion)               // App Auto-Updater
		r.Get("/app/version/{platform}", sc.GetAppVersionByPlatform)         // App Auto-Updater
		r.Post("/reports/telemetry-error", telc.LogFrontendError)            // Both
		r.Get("/images/*", upc.ServeImage)                                   // Both
	})

	// 🛍️ Customer Route Group (/api/v1/customer)
	r.Route("/api/v1/customer", func(r chi.Router) {
		r.Use(middleware.OptionalJWTAuth(cfg.Jwt))

		r.Get("/products/search/suggestions", pc.GetSearchSuggestions)
		r.Get("/products", pc.ListCustomerProducts)
		r.Get("/products/nearby", pc.FindNearby)
		r.Get("/products/{id}", pc.GetByID)
		r.Get("/products/slug/{slug}", pc.GetBySlug)
		r.Get("/products/{productId}/variants", locationc.GetPublicVariants)
		r.Get("/shops", sc.List)
		r.Get("/shops/{id}", sc.GetByID)
		r.Get("/shops/slug/{slug}", sc.GetBySlug)
		r.Get("/shops/{slug}/offers", loyc.ListOffers)
		r.Get("/shops/{slug}/reviews", revc.List)
		r.Get("/offers", loyc.ListAllOffers)
		r.Get("/receipts/{bill_number}", posc.ViewPublicReceiptPDF)

		// In-Store Scan & Go Self Checkout (Customer Cart)
		r.Post("/scan-go/session", scanc.StartSession)
		r.Post("/scan-go/session/{id}/items", scanc.AddItem)
		r.Put("/scan-go/session/{id}/items/{itemId}", scanc.UpdateItem)
		r.Get("/scan-go/session/{id}", scanc.GetSessionDetails)

		// Customer Khata, Loyalty & Item Hold Reservations (JWT Required)
		r.Group(func(r chi.Router) {
			r.Use(middleware.JWTAuth(cfg.Jwt))
			r.Get("/loyalty", loyc.GetUserLoyalty)
			r.Post("/shops/{slug}/reviews", revc.AddOrUpdate)

			r.Get("/khata", custKhatac.GetCustomerKhataSummary)
			r.Get("/khata/{khataId}/transactions", custKhatac.GetCustomerKhataPassbook)
			r.Post("/khata/{khataId}/dispute", custKhatac.DisputeTransaction)
			r.Post("/khata/{khataId}/pay-upi", custKhatac.SubmitUPIPayment)
			r.Get("/khata/{khataId}/statement.pdf", custKhatac.DownloadCustomerPDF)

			r.Post("/reservations", resc.Create)
			r.Get("/reservations", resc.ListUserReservations)
			r.Post("/reservations/{id}/pay-upi", resc.SubmitUPIPayment)
			r.Post("/reservations/{id}/cancel", resc.CancelUserReservation)
			r.Get("/ws", wsc.ServeCustomerWebSocket) // Personal live orders & notifications
		})
	})
}
