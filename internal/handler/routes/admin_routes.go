package routes

import (
	"shopMe/internal/app"
	"shopMe/internal/middleware"
	"shopMe/internal/utils"
)

func registerAdminRoutes(r *routeGroup, c *app.Container) {
	uc := c.Controllers.User
	modc := c.Controllers.Moderation
	catc := c.Controllers.Category
	telc := c.Controllers.Telemetry
	mcc := c.Controllers.MasterCatalog
	backupc := c.Controllers.Backup
	config, err := utils.MustLoad()
	if err != nil {
		panic(err)
	}

	// Admin protected routes (Role: admin required)
	r.Route("/admin", func(r *routeGroup) {
		r.Use(middleware.JWTAuth(config.Jwt))
		r.Use(middleware.RequireRole("admin"))

		r.Get("/stats", modc.GetStats)                            // Admin
		r.Get("/shops", modc.ListAdminShops)                      // Admin
		r.Patch("/shops/{id}/status", modc.UpdateAdminShopStatus) // Admin
		r.Post("/shops/{id}/ban", modc.BanShop)                   // Admin
		r.Post("/shops/batch", modc.BatchDeleteAdminShops)        // Admin
		r.Delete("/shops/{id}", modc.DeleteAdminShop)             // Admin

		r.Get("/reports", modc.ListReports)                 // Admin
		r.Post("/reports/{id}/resolve", modc.ResolveReport) // Admin

		r.Get("/banned-entities", modc.ListBannedEntities)  // Admin
		r.Post("/banned-entities", modc.AddBannedEntity)    // Admin
		r.Delete("/banned-entities/{id}", modc.UnbanEntity) // Admin

		// Category management
		r.Get("/categories", catc.AdminList)           // Admin
		r.Post("/categories", catc.AdminCreate)        // Admin
		r.Put("/categories/{id}", catc.AdminUpdate)    // Admin
		r.Delete("/categories/{id}", catc.AdminDelete) // Admin

		// User & Merchant management
		r.Get("/users", uc.AdminListUsers)                      // Admin
		r.Patch("/users/{id}/status", uc.AdminUpdateUserStatus) // Admin
		r.Delete("/users/{id}", uc.AdminDeleteUser)             // Admin

		// 24-Hour Developer Error Telemetry Vault & Live Performance Metrics
		r.Get("/errors", telc.GetAdminErrors)                         // Admin
		r.Delete("/errors/clear", telc.ClearAdminErrors)              // Admin
		r.Get("/performance-metrics", telc.GetLivePerformanceMetrics) // Admin

		// Master Catalog Curation & Governance (Admin Only)
		r.Get("/catalog/products", mcc.ListMasterProducts)                                       // Admin
		r.Post("/catalog/products", mcc.CreateMasterProduct)                                     // Admin
		r.Put("/catalog/products/{id}", mcc.UpdateMasterProduct)                                 // Admin
		r.Delete("/catalog/products/{id}", mcc.DeleteMasterProduct)                              // Admin
		r.Post("/catalog/products/batch", mcc.AdminBatchDeleteMasterProducts)                    // Admin
		r.Delete("/catalog/products/all", mcc.AdminDeleteAllMasterProducts)                      // Admin
		r.Get("/catalog/stats", mcc.GetMasterStats)                                              // Admin
		r.Post("/catalog/bulk-seed", mcc.BulkSeed)                                               // Admin
		r.Get("/catalog/barcode-requests", mcc.AdminListBarcodeSubmissions)                      // Admin
		r.Post("/catalog/barcode-requests/{id}/approve", mcc.AdminApproveBarcodeProduct)         // Admin
		r.Post("/catalog/barcode-requests/{id}/reject", mcc.AdminRejectBarcodeProduct)           // Admin
		r.Patch("/catalog/products/{id}/barcode-approval", mcc.AdminToggleMasterBarcodeApproval) // Admin

		// Product Soft-Delete, Governance & Full Admin Write
		r.Get("/products", mcc.AdminListAllProducts)                         // Admin
		r.Put("/products/{id}", mcc.AdminUpdateProduct)                      // Admin
		r.Patch("/products/{id}/status", mcc.AdminToggleProductStatus)       // Admin
		r.Get("/products/soft-deleted", mcc.ListSoftDeletedProducts)         // Admin
		r.Post("/products/{id}/restore", mcc.RestoreProduct)                 // Admin
		r.Delete("/products/{id}", mcc.AdminHardDeleteProduct)               // Admin
		r.Post("/products/batch", mcc.AdminBatchHardDeleteProducts)          // Admin
		r.Delete("/products/all", mcc.AdminHardDeleteAllSoftDeletedProducts) // Admin

		// Database Backups & Snapshots (Admin Only)
		r.Post("/backup/trigger", backupc.TriggerOnDemandBackup) // Admin
		r.Get("/backups", backupc.ListCloudBackups)              // Admin
	})
}
