package routes

import (
	"net/http"
	"shopMe/internal/app"
	"shopMe/internal/middleware"
	"shopMe/internal/utils"
)

// registerPOSAndOpsRoutes registers shared POS, Drawer, Scan & Go, Claims, Batches, Micro-Plans & EOD PDF routes.
func registerPOSAndOpsRoutes(sub *routeGroup, c *app.Container) {
	marginc := c.Controllers.Margin
	scanc := c.Controllers.ScanAndGo
	claimc := c.Controllers.DamageClaim
	returnLookupc := c.Controllers.ReturnLookup
	batchc := c.Controllers.Batch
	microPlanc := c.Controllers.MicroPlan
	eodc := c.Controllers.EODReport

	// POS Financial Shield & Counter Velocity Hotkeys
	sub.Get("/pos/hotkeys", marginc.ListHotkeys)
	sub.Post("/pos/hotkeys", marginc.CreateHotkey)
	sub.Delete("/pos/hotkeys/{id}", marginc.DeleteHotkey)
	sub.Post("/pos/hotkeys/auto-populate", marginc.AutoPopulateHotkeys)

	// Scan & Go Counter Verification & 1-Tap Checkout
	sub.Get("/pos/scan-go/verify/{code}", scanc.VerifyAtCounter)
	sub.Post("/pos/scan-go/convert/{code}", scanc.ConvertToBill)

	// Company Damage & Expiry Claim Vault
	sub.Post("/claims", claimc.CreateClaim)
	sub.Get("/claims", claimc.ListClaims)
	sub.Patch("/claims/{id}/status", claimc.UpdateClaimStatus)
	sub.Get("/claims/distributor/summary", claimc.GetDistributorStatement)

	// Reverse Return Lookup (Receiptless Returns)
	sub.Get("/pos/returns/lookup", returnLookupc.LookupReturn)

	// Batch Expiry Radar & Near-Expiry Auto-Markdown Engine
	sub.Post("/batches", batchc.CreateBatch)
	sub.Get("/batches/near-expiry", batchc.ListNearExpiry)
	sub.Get("/batches/summary", batchc.GetExpirySummary)
	sub.Post("/batches/markdown-scan", batchc.RunMarkdownScan)
	sub.Put("/batches/{id}/markdown", batchc.ApplyMarkdown)
	sub.Post("/batches/{id}/write-off", batchc.WriteOffBatch)

	// Khata Micro-Installments / Daily Chillar Settle
	sub.Post("/khata/micro-plans", microPlanc.CreatePlan)
	sub.Post("/khata/micro-plans/{id}/pay", microPlanc.RecordPayment)
	sub.Get("/khata/micro-plans/{id}", microPlanc.GetPlanSummary)
	sub.Get("/khata/micro-plans", microPlanc.ListPlans)

	// Automated End-of-Day P&L PDF via Pure Go gopdf Engine
	sub.Get("/pos/day-close/eod-report.pdf", eodc.DownloadEndOfDayPLPDF)
}

func registerMerchantRoutes(r *routeGroup, c *app.Container) {
	cfg, err := utils.MustLoad()
	if err != nil {
		panic(err)
	}

	sc := c.Controllers.Shop
	catc := c.Controllers.Category
	pc := c.Controllers.Product
	resc := c.Controllers.Reservation
	invc := c.Controllers.Inventory
	procurementc := c.Controllers.Procurement
	khatac := c.Controllers.Khata
	ac := c.Controllers.Analytics
	loyc := c.Controllers.Loyalty
	aic := c.Controllers.AI
	posc := c.Controllers.POS
	locationc := c.Controllers.Location
	batchc := c.Controllers.Batch
	eodc := c.Controllers.EODReport
	copilotc := c.Controllers.Copilot

	// 🏪 Merchant / Shop Owner Route Group (/api/v1/merchant)
	r.Route("/api/v1/merchant", func(r *routeGroup) {
		r.Use(middleware.JWTAuth(cfg.Jwt))
		r.Use(middleware.RequireRole("merchant", "shop_owner", "staff", "admin"))

		r.Get("/products", pc.ListMerchantProducts)
		r.Post("/products/backup", pc.StartProductBackup)
		r.Get("/products/{first}/{second}", func(w http.ResponseWriter, r *http.Request) {
			first, second := r.PathValue("first"), r.PathValue("second")
			if first == "backup" {
				r.SetPathValue("jobId", second)
				pc.GetProductBackupStatus(w, r)
				return
			}
			if second == "variants" {
				r.SetPathValue("productId", first)
				locationc.ListVariants(w, r)
				return
			}
			http.NotFound(w, r)
		})
		r.Get("/products/backup/{jobId}/download", pc.DownloadProductBackup)
		r.Get("/categories", catc.ListMyShopCategories)
		r.Post("/categories", catc.CreateShopCategory)
		r.Put("/categories/{id}", catc.UpdateShopCategory)
		r.Delete("/categories/{id}", catc.DeleteShopCategory)

		// Merchant Procurement & Mandi Checklists
		r.Get("/procurement", procurementc.List)
		r.Post("/procurement", procurementc.Create)
		r.Post("/procurement/batch", procurementc.CreateBatch)
		r.Put("/procurement/{id}", procurementc.Update)
		r.Post("/procurement/toggle/{id}", procurementc.Toggle)
		r.Delete("/procurement/{id}", procurementc.Delete)
		r.Post("/procurement/clear-completed", procurementc.ClearCompleted)

		// Merchant Wholesalers / Suppliers Directory
		r.Get("/wholesalers", procurementc.ListWholesalers)
		r.Post("/wholesalers", procurementc.CreateWholesaler)
		r.Put("/wholesalers/{id}", procurementc.UpdateWholesaler)
		r.Delete("/wholesalers/{id}", procurementc.DeleteWholesaler)

		// AI Retail Merchant Co-Pilot & Autonomous Merchandising Engine
		r.Get("/copilot/daily-prescriptions", copilotc.GetDailyPrescriptions)
		r.Post("/copilot/prescriptions/{id}/execute", copilotc.ExecutePrescription)
		r.Get("/copilot/dead-capital", copilotc.GetDeadCapitalSummary)
		r.Post("/copilot/evaluate-bargain", copilotc.EvaluateBargain)
		r.Post("/copilot/recalculate", copilotc.Recalculate)

		// Shop-scoped aliases
		r.Get("/shops/me/copilot/daily-prescriptions", copilotc.GetDailyPrescriptions)
		r.Post("/shops/me/copilot/prescriptions/{id}/execute", copilotc.ExecutePrescription)
		r.Get("/shops/me/copilot/dead-capital", copilotc.GetDeadCapitalSummary)
		r.Post("/shops/me/copilot/evaluate-bargain", copilotc.EvaluateBargain)
		r.Post("/shops/me/copilot/recalculate", copilotc.Recalculate)

		r.Get("/shop/dashboard", sc.GetMerchantDashboard)
		r.Get("/shop/digest", sc.GetDailyDigest)
		r.Patch("/shop/status", sc.ToggleStatus)

		// Merchant Store Analytics
		r.Get("/analytics/profit", ac.GetMonthlyProfit)
		r.Get("/analytics/matrix", ac.GetProductMatrix)
		r.Get("/analytics/pulse", ac.GetDukaanPulse)
		r.Get("/analytics/advisor", ac.GetBusinessAdvisor)
		r.Get("/analytics/evening-digest", ac.GetEveningDigest)

		// Merchant Inventory & Reorder Operations
		r.Get("/inventory/low-stock", invc.GetLowStockAlerts)
		r.Post("/inventory/adjust", invc.AdjustStock)
		r.Get("/inventory/reorder-pdf", invc.DownloadReorderSheetPDF)

		// Multi-Store Godowns & Location-Aware Inventory
		r.Get("/locations", locationc.ListLocations)
		r.Post("/locations", locationc.CreateLocation)
		r.Put("/locations/{id}", locationc.UpdateLocation)
		r.Get("/locations/{id}/inventory", locationc.GetLocationInventory)
		r.Post("/locations/adjust", locationc.AdjustStock)

		// Apparel & Beauty Variant Matrix (Sizes, Colors, Shades, Expiry)
		r.Post("/products/{productId}/variants", locationc.CreateVariant)
		r.Post("/products/{productId}/variants/matrix", locationc.GenerateVariantMatrix)
		r.Put("/products/variants/{variantId}", locationc.UpdateVariant)
		r.Delete("/products/variants/{variantId}", locationc.DeleteVariant)

		// Stock Transfers State Machine (Godown <-> Store Requisitions)
		r.Get("/transfers", locationc.ListTransfers)
		r.Post("/transfers", locationc.CreateTransfer)
		r.Get("/transfers/{id}", locationc.GetTransfer)
		r.Patch("/transfers/{id}/status", locationc.UpdateTransferStatus)

		// Merchant Offers & In-Store Returns
		r.Get("/offers", loyc.ListShopOffers)
		r.Post("/offers", loyc.CreateOffer)
		r.Put("/offers/{id}", loyc.UpdateOffer)
		r.Patch("/offers/{id}/toggle", loyc.ToggleOffer)
		r.Delete("/offers/{id}", loyc.DeleteOffer)
		r.Get("/offers/history", loyc.GetOfferHistory)
		r.Get("/returns", loyc.ListReturns)
		r.Post("/returns", loyc.ProcessReturn)

		// Merchant In-Store Pickup Holds & Counter POS Billing
		r.Get("/reservations", resc.ListShopReservations)
		r.Post("/reservations/verify", resc.VerifyShopReservation)
		r.Post("/reservations/{id}/verify-upi", resc.VerifyUPIPayment)
		r.Post("/reservations/{id}/cancel", resc.CancelShopReservation)
		r.Post("/pos/checkout", posc.CreateSale)
		r.Get("/pos/summary", posc.GetDailySummary)

		registerPOSAndOpsRoutes(r, c)

		// Batch routes aliases under /shops/me
		r.Post("/shops/me/batches", batchc.CreateBatch)
		r.Get("/shops/me/batches/near-expiry", batchc.ListNearExpiry)
		r.Get("/shops/me/batches/summary", batchc.GetExpirySummary)
		r.Post("/shops/me/batches/markdown-scan", batchc.RunMarkdownScan)
		r.Put("/shops/me/batches/{id}/markdown", batchc.ApplyMarkdown)
		r.Post("/shops/me/batches/{id}/write-off", batchc.WriteOffBatch)

		// Khata transaction management
		r.Put("/khata/{id}/transactions/{txId}", khatac.UpdateTransaction)
		r.Delete("/khata/{id}/transactions/{txId}", khatac.DeleteTransaction)

		// Automated End-of-Day P&L PDF alias under /shops/me
		r.Get("/shops/me/pos/eod-report.pdf", eodc.DownloadEndOfDayPLPDF)

		// Product Vision & Studio Ingestion (Add Product)
		r.Post("/ai/scan-product", aic.ScanProduct)
		r.Post("/ai/mandi-scan", aic.ScanMandiItem)
		r.Post("/ai/voice-entry", aic.ParseVoiceEntry)

		// Merchant Udhar Ledger
		r.Get("/khata/summary", khatac.GetSummary)
		r.Get("/khata/customers", khatac.ListCustomers)
		r.Get("/khata/customers/{mobile}", khatac.GetCustomerHistory)
		r.Delete("/khata/customers/{khataId}", khatac.DeleteCustomer)
		r.Delete("/khata/{id}", khatac.DeleteCustomer)
		r.Post("/khata/credit", khatac.RecordCredit)
		r.Post("/khata/payment/{mobile}", khatac.RecordPayment)
		r.Get("/khata/reminder/{mobile}", khatac.GetPaymentReminder)
	})

	// 🌐 Direct /api Aliases for POS, Drawer, Claims, Batches, Khata & Scan-Go
	r.Route("/api", func(r *routeGroup) {
		r.Use(middleware.JWTAuth(cfg.Jwt))
		registerPOSAndOpsRoutes(r, c)
	})
}
