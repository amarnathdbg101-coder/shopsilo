package routes

import (
	"shopMe/internal/app"
	"shopMe/internal/middleware"
	"shopMe/internal/utils"

	"github.com/go-chi/chi/v5"
)

func registerProtectedRoutes(r chi.Router, c *app.Container) {
	config, err := utils.MustLoad()
	if err != nil {
		panic(err)
	}

	uc := c.Controllers.User
	sc := c.Controllers.Shop
	catc := c.Controllers.Category
	pc := c.Controllers.Product
	upc := c.Controllers.Upload
	resc := c.Controllers.Reservation
	revc := c.Controllers.Review
	invc := c.Controllers.Inventory
	expc := c.Controllers.Expense
	procurementc := c.Controllers.Procurement
	khatac := c.Controllers.Khata
	custKhatac := c.Controllers.CustomerKhata
	ac := c.Controllers.Analytics
	loyc := c.Controllers.Loyalty
	aic := c.Controllers.AI
	posc := c.Controllers.POS
	wsc := c.Controllers.WebSocket
	copilotc := c.Controllers.Copilot
	mcc := c.Controllers.MasterCatalog

	// Protected routes (JWT authentication required)
	r.Group(func(r chi.Router) {
		r.Use(middleware.JWTAuth(config.Jwt))

		// User profile actions
		r.Get("/user/me", uc.GetProfile)                                                             // Both
		r.Get("/user/bootstrap", uc.GetBootstrapData)                                                // Both
		r.Get("/user/loyalty", loyc.GetUserLoyalty)                                                  // Customer
		r.Put("/user/profile", uc.UpdateProfile)                                                     // Both
		r.With(middleware.UploadRateLimiter.Middleware()).Post("/user/avatar", upc.UploadUserAvatar) // Both

		// Customer Khata & Dual-Entry Udhar Passbook
		r.Get("/customer/khata", custKhatac.GetCustomerKhataSummary)                         // Customer
		r.Get("/customer/khata/{khataId}/transactions", custKhatac.GetCustomerKhataPassbook) // Customer
		r.Post("/customer/khata/{khataId}/dispute", custKhatac.DisputeTransaction)           // Customer
		r.Post("/customer/khata/{khataId}/pay-upi", custKhatac.SubmitUPIPayment)             // Customer
		r.Get("/customer/khata/{khataId}/statement.pdf", custKhatac.DownloadCustomerPDF)     // Customer

		// Shop Owner management
		r.Post("/shops", sc.Create)                                                                      // Shop
		r.Get("/shops/me", sc.GetMyShop)                                                                 // Shop
		r.Get("/shops/me/branches", sc.ListMyBranches)                                                   // Shop
		r.Get("/shops/me/dashboard", sc.GetMerchantDashboard)                                            // Shop
		r.Get("/shops/me/qr", sc.GetMyShopQR)                                                            // Shop
		r.Get("/shops/me/standee.pdf", sc.GetMyShopStandeePDF)                                           // Shop Printable Standee
		r.Get("/shops/me/digest", sc.GetDailyDigest)                                                     // Shop
		r.Put("/shops/me", sc.UpdateMyShop)                                                              // Shop
		r.Patch("/shops/me/status", sc.ToggleStatus)                                                     // Shop
		r.Delete("/shops/me", sc.DeleteMyShop)                                                           // Shop
		r.Post("/shops/me/restore", sc.RestoreMyShop)                                                    // Shop
		r.Get("/shops/me/ws", wsc.ServeShopWebSocket)                                                    // Shop
		r.With(middleware.UploadRateLimiter.Middleware()).Post("/shops/me/images", upc.UploadShopImages) // Shop

		// Shop Product & Category management
		r.Get("/shops/me/categories", catc.ListMyShopCategories)                                            // Shop
		r.Post("/shops/me/categories", catc.CreateShopCategory)                                             // Shop
		r.Put("/shops/me/categories/{id}", catc.UpdateShopCategory)                                         // Shop
		r.Delete("/shops/me/categories/{id}", catc.DeleteShopCategory)                                      // Shop
		r.Get("/shops/me/products", pc.ListMyShopProducts)                                                  // Shop
		r.Get("/shops/me/products/barcode/{barcode}", pc.GetByBarcode)                                      // Shop
		r.Get("/shops/me/catalog/lookup/{barcode}", mcc.Lookup)                                             // Master Catalog 1-Tap Lookup
		r.Get("/catalog/barcode/{barcode}", mcc.Lookup)                                                     // Master Catalog 1-Tap Lookup Alias
		r.With(middleware.MutationRateLimiter.Middleware()).Post("/products", pc.Create)                    // Shop
		r.With(middleware.MutationRateLimiter.Middleware()).Post("/shops/me/products", pc.Create)           // Shop Alias
		r.Put("/products/{id}", pc.Update)                                                                  // Shop
		r.Put("/shops/me/products/{id}", pc.Update)                                                         // Shop Alias
		r.Delete("/products/{id}", pc.Delete)                                                               // Shop
		r.Delete("/shops/me/products/{id}", pc.Delete)                                                      // Shop Alias
		r.Delete("/shops/me/products/batch", pc.BatchDelete)                                                // Shop
		r.Post("/shops/me/products/batch-delete", pc.BatchDelete)                                           // Shop Alias (proxy-safe POST)
		r.Patch("/shops/me/products/batch-status", pc.BatchToggleStatus)                                    // Shop
		r.With(middleware.UploadRateLimiter.Middleware()).Post("/products/images", upc.UploadProductImages) // Shop
	r.With(middleware.UploadRateLimiter.Middleware()).Post("/products/video", upc.UploadProductVideo)   // Shop
		r.Post("/shops/me/products/{id}/markdown", pc.ApplyClearanceMarkdown)                               // Shop
		r.Post("/shops/me/products/bulk-import", pc.BulkImport)                                             // Shop
		r.Get("/shops/me/products/import-template.csv", pc.DownloadImportTemplate)                          // Shop
		r.Get("/shops/me/products/import-template.xlsx", pc.DownloadImportTemplate)                         // Shop
		r.Get("/shops/me/products/import-template", pc.DownloadImportTemplate)                              // Shop

		// Shop Inventory & Wholesale Restock
		r.Post("/shops/me/inventory/adjust", invc.AdjustStock)                           // Shop
		r.Get("/shops/me/inventory/low-stock", invc.GetLowStockAlerts)                   // Shop
		r.Post("/shops/me/inventory/alerts/{id}/dismiss", invc.DismissStockAlert)        // Shop
		r.Get("/shops/me/inventory/demand-watchlist", invc.GetDemandWatchlist)           // Shop
		r.Get("/shops/me/inventory/reorder-sheet.pdf", invc.DownloadReorderSheetPDF)     // Shop
		r.Post("/shops/me/inventory/procurement-pdf", invc.GenerateCustomProcurementPDF) // Shop
		r.Get("/shops/me/inventory/reorder/whatsapp", invc.GetSupplierReorderWhatsApp)   // Shop
		r.Get("/shops/me/inventory/missing-cost", invc.GetMissingCostProducts)           // Shop

		// Shop Analytics & Profit Intelligence
		r.Get("/shops/me/analytics/pulse", ac.GetDukaanPulse)             // Shop
		r.Get("/shops/me/analytics/advisor", ac.GetBusinessAdvisor)       // Shop
		r.Get("/shops/me/analytics/evening-digest", ac.GetEveningDigest)  // Shop
		r.Get("/shops/me/analytics/profit", ac.GetMonthlyProfit)          // Shop
		r.Get("/shops/me/analytics/products", ac.GetProductMatrix)        // Shop
		r.Get("/shops/me/analytics/intelligence", ac.GetShopIntelligence) // Shop
		r.Get("/shops/me/analytics/ca-export.csv", ac.DownloadCACSV)      // Shop

		// Shop Counter POS & Digital Receipts
		r.Post("/shops/me/pos/sale", posc.CreateSale)
		r.Get("/shops/me/pos/sales", posc.ListSales)                                         // Shop
		r.Post("/shops/me/pos/sales/{billNumber}/cancel", posc.CancelBill)                   // Shop
		r.Get("/shops/me/pos/customer-check", posc.GetCustomerCreditCheck)                   // Shop
		r.Get("/shops/me/pos/daily-summary", posc.GetDailySummary)                           // Shop
		r.Get("/shops/me/pos/summary", posc.GetDailySummary)                                 // Shop
		r.Get("/shops/me/pos/scan/{sku}", posc.ScanBarcode)                                  // Shop
		r.Get("/shops/me/pos/receipts/{bill_number}", posc.DownloadReceiptPDF)               // Shop
		r.Get("/shops/me/pos/receipts/{bill_number}/share", posc.ShareBill)                  // Shop
		r.Get("/shops/me/pos/day-close", posc.GetDailyCloseReport)                           // Shop
		r.Get("/shops/me/pos/gst-report", posc.GetMonthlyGSTReport)                          // Shop
		r.Post("/shops/me/pos/park", posc.ParkBill)                                          // Shop
		r.Get("/shops/me/pos/park", posc.ListParkedBills)                                    // Shop
		r.Get("/shops/me/pos/park/{id}", posc.GetParkedBill)                                 // Shop
		r.Delete("/shops/me/pos/park/{id}", posc.DeleteParkedBill)                           // Shop
		r.Get("/shops/me/pos/weekly-scorecard", posc.GetWeeklyScorecard)                     // Shop
		r.Get("/shops/me/pos/customers/{phone}/recent-basket", posc.GetCustomerRecentBasket) // Shop
		r.Post("/shops/me/pos/returns", posc.ProcessPOSReturn)                               // Shop

		// Shop Expenses (Dukan ke Roz ke Kharche)
		r.Post("/shops/me/expenses", expc.CreateExpense)        // Shop
		r.Get("/shops/me/expenses", expc.ListExpenses)          // Shop
		r.Delete("/shops/me/expenses/{id}", expc.DeleteExpense) // Shop

		// Shop Procurement & Mandi Purchase Checklists
		r.Get("/shops/me/procurement", procurementc.List)
		r.Post("/shops/me/procurement", procurementc.Create)
		r.Put("/shops/me/procurement/{id}", procurementc.Update)
		r.Post("/shops/me/procurement/toggle/{id}", procurementc.Toggle)
		r.Delete("/shops/me/procurement/{id}", procurementc.Delete)
		r.Post("/shops/me/procurement/clear-completed", procurementc.ClearCompleted)

		// Shop Wholesalers Directory
		r.Get("/shops/me/wholesalers", procurementc.ListWholesalers)
		r.Post("/shops/me/wholesalers", procurementc.CreateWholesaler)
		r.Put("/shops/me/wholesalers/{id}", procurementc.UpdateWholesaler)
		r.Delete("/shops/me/wholesalers/{id}", procurementc.DeleteWholesaler)

		// AI Retail Merchant Co-Pilot & Autonomous Merchandising Engine
		r.Get("/shops/me/copilot/daily-prescriptions", copilotc.GetDailyPrescriptions)
		r.Post("/shops/me/copilot/prescriptions/{id}/execute", copilotc.ExecutePrescription)
		r.Get("/shops/me/copilot/dead-capital", copilotc.GetDeadCapitalSummary)
		r.Post("/shops/me/copilot/evaluate-bargain", copilotc.EvaluateBargain)
		r.Post("/shops/me/copilot/recalculate", copilotc.Recalculate)

		// Root aliases for copilot
		r.Get("/copilot/daily-prescriptions", copilotc.GetDailyPrescriptions)
		r.Post("/copilot/prescriptions/{id}/execute", copilotc.ExecutePrescription)
		r.Get("/copilot/dead-capital", copilotc.GetDeadCapitalSummary)
		r.Post("/copilot/evaluate-bargain", copilotc.EvaluateBargain)
		r.Post("/copilot/recalculate", copilotc.Recalculate)

		// Root aliases for AI vision scanners (backward-compatible with /ai/* clients)
		r.With(middleware.RequireRole("merchant", "shop_owner", "staff", "admin")).Post("/ai/scan-product", aic.ScanProduct)
		r.With(middleware.RequireRole("merchant", "shop_owner", "staff", "admin")).Post("/ai/mandi-scan", aic.ScanMandiItem)
		r.With(middleware.RequireRole("merchant", "shop_owner", "staff", "admin")).Post("/ai/voice-entry", aic.ParseVoiceEntry)
		r.With(middleware.RequireRole("merchant", "shop_owner", "staff", "admin")).Post("/shops/me/ai/voice-entry", aic.ParseVoiceEntry)

		// Shop Customer Khata (Udhar & settlement passbook)
		r.Get("/shops/me/khata/summary", khatac.GetSummary)                                    // Shop
		r.Get("/shops/me/khata/aging", khatac.GetAgingReport)                                  // Shop
		r.Get("/shops/me/khata", khatac.ListCustomers)                                         // Shop
		r.Delete("/shops/me/khata/{khataId}", khatac.DeleteCustomer)                           // Shop
		r.Get("/shops/me/khata/{mobile}", khatac.GetCustomerHistory)                           // Shop
		r.Get("/shops/me/khata/{mobile}/statement", khatac.GetCustomerHistory)                 // Shop
		r.Get("/shops/me/khata/{mobile}/reminder", khatac.GetPaymentReminder)                  // Shop
		r.Get("/shops/me/khata/{mobile}/statement.pdf", khatac.DownloadStatementPDF)           // Shop
		r.Get("/shops/me/khata/{mobile}/statement/share", khatac.GetStatementShare)            // Shop
		r.Put("/shops/me/khata/{mobile}/credit-limit", khatac.UpdateCreditLimit)               // Shop
		r.Post("/shops/me/khata", khatac.RecordCredit)                                         // Shop
		r.Post("/shops/me/khata/{mobile}/payment", khatac.RecordPayment)                       // Shop
		r.Post("/shops/me/khata/{id}/request-closure", khatac.RequestClosure)                  // Shop
		r.Post("/shops/me/khata/{id}/verify-closure-otp", khatac.VerifyClosureOTP)             // Shop
		r.Post("/shops/me/khata/{id}/transactions/{txId}/reverse", khatac.ReverseTransaction)  // Shop
		r.Post("/shops/me/khata/{id}/transactions/{txId}/verify-upi", khatac.VerifyUPIPayment) // Shop
		r.Put("/shops/me/khata/{id}/transactions/{txId}", khatac.UpdateTransaction)            // Shop
		r.Delete("/shops/me/khata/{id}/transactions/{txId}", khatac.DeleteTransaction)         // Shop
		r.Patch("/shops/me/khata/transactions/{id}/notes", khatac.UpdateTransactionNotes)      // Shop
		r.Post("/shops/me/khata/{id}/dispute/{txId}/resolve", khatac.ResolveDispute)           // Shop
		r.Post("/shops/me/khata/{id}/promise-date", khatac.SetPromiseToPay)                    // Shop
		r.Get("/shops/me/khata/{mobile}/trust-score", khatac.GetCustomerTrustScore)            // Shop

		// Customer Digital Khata & Udhar Passbook (Dual-Entry Ledger)
		r.Post("/customer/khata/{khataId}/request-closure", custKhatac.RequestClosure)       // Customer
		r.Post("/customer/khata/{khataId}/verify-closure-otp", custKhatac.VerifyClosureOTP)  // Customer
		r.Put("/customer/khata/{khataId}/otp-protection", custKhatac.SetCreditOTPProtection) // Customer
		r.Post("/customer/khata/{khataId}/promise-date", custKhatac.SetPromiseToPay)         // Customer

		// Shop Returns & VIP Offers
		r.Get("/shops/me/offers", loyc.ListShopOffers)            // Shop
		r.Post("/shops/me/offers", loyc.CreateOffer)              // Shop
		r.Put("/shops/me/offers/{id}", loyc.UpdateOffer)          // Shop
		r.Patch("/shops/me/offers/{id}/toggle", loyc.ToggleOffer) // Shop
		r.Delete("/shops/me/offers/{id}", loyc.DeleteOffer)       // Shop
		r.Get("/shops/me/offers/history", loyc.GetOfferHistory)   // Shop
		r.Post("/shops/me/returns", loyc.ProcessReturn)           // Shop
		r.Get("/shops/me/returns", loyc.ListReturns)              // Shop

		// In-Store Item Reservations (Customer)
		r.Post("/reservations", resc.Create)                            // Customer
		r.Get("/reservations", resc.ListUserReservations)               // Customer
		r.Get("/reservations/{id}", resc.GetByID)                       // Customer
		r.Post("/reservations/{id}/cancel", resc.CancelUserReservation)    // Customer
		r.Post("/reservations/{id}/pay-upi", resc.SubmitUPIPayment)      // Customer

		// In-Store Reservations (Shopkeeper counter management)
		r.Get("/shops/me/reservations", resc.ListShopReservations)                  // Shop
		r.Post("/shops/me/reservations/verify", resc.VerifyShopReservation)         // Shop
		r.Post("/shops/me/reservations/{id}/verify-upi", resc.VerifyUPIPayment)     // Shop
		r.Post("/shops/me/reservations/{id}/cancel", resc.CancelShopReservation)    // Shop

		// Shop Reviews (Customer)
		r.Post("/shops/{slug}/reviews", revc.AddOrUpdate) // Customer
		r.Delete("/shops/{slug}/reviews", revc.Delete)    // Customer
	})
}
