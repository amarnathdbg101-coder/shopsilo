package services

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"shopMe/internal/handler/model"
)

func TestProductBackupFormatsAndSecurity(t *testing.T) {
	products := []*model.Product{
		{
			ID:                "p1",
			Name:              "टाटा नमक 1kg",
			SKU:               "SALT-01",
			CategoryName:      "Grocery",
			Price:             28.0,
			CostPrice:         22.0,
			MRP:               30.0,
			StockQuantity:     50,
			MinStock:          5,
			LowStockThreshold: 10,
			BaseUnit:          "pcs",
			GSTRate:           0.0,
			IsActive:          true,
			Tags:              []string{"salt", "daily"},
			Description:       "Iodized salt",
			Attributes:        map[string]interface{}{"barcode": "8901234567890"},
			UpdatedAt:         time.Now(),
		},
		{
			ID:            "p2",
			Name:          "=CMD|' /C calc'!A0",
			SKU:           "+SUM(1,2)",
			CategoryName:  "Test",
			Price:         100.0,
			StockQuantity: 10,
			IsActive:      true,
			UpdatedAt:     time.Now(),
		},
	}

	// 1. CSV with UTF-8 BOM & formula injection neutralization
	csvBytes, err := renderProductsBackupCSV(products)
	if err != nil {
		t.Fatalf("renderProductsBackupCSV failed: %v", err)
	}
	if !bytes.HasPrefix(csvBytes, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("expected UTF-8 BOM prefix on CSV")
	}
	csvStr := string(csvBytes)
	if !strings.Contains(csvStr, "'=CMD") || !strings.Contains(csvStr, "'+SUM") {
		t.Fatalf("expected formula injection neutralization in CSV, got: %s", csvStr)
	}

	// 2. Excel (.xlsx)
	xlsxBytes, err := renderProductsBackupExcel("Test Store", products)
	if err != nil {
		t.Fatalf("renderProductsBackupExcel failed: %v", err)
	}
	if len(xlsxBytes) < 1000 || !bytes.HasPrefix(xlsxBytes, []byte("PK")) {
		t.Fatalf("expected valid zip-based .xlsx bytes, got %d bytes", len(xlsxBytes))
	}

	// 3. PDF (Landscape A4 with mixed Hindi + English)
	pdfBytes, err := renderProductsBackupPDF("रमेश किराना Store", products)
	if err != nil {
		t.Fatalf("renderProductsBackupPDF failed: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("expected valid PDF header")
	}

	// 4. Tenant/User isolation on job store
	job := &ProductBackupJobInfo{
		JobID:     "job-isolation-1",
		UserID:    "user-owner-1",
		ShopID:    "shop-1",
		Format:    "csv",
		Status:    BackupStatusReady,
		ExpiresAt: time.Now().Add(5 * time.Minute),
		data:      csvBytes,
	}
	globalProductBackupStore.put(job)

	svc := &ProductService{}
	if _, err := svc.GetProductBackupStatus("other-user", "job-isolation-1"); err == nil {
		t.Fatalf("expected unauthorized error for different user")
	}
	if _, _, _, err := svc.GetProductBackupFile("other-user", "job-isolation-1"); err == nil {
		t.Fatalf("expected unauthorized download error for different user")
	}
	got, _, _, err := svc.GetProductBackupFile("user-owner-1", "job-isolation-1")
	if err != nil || len(got) != len(csvBytes) {
		t.Fatalf("expected owner download to succeed, err=%v", err)
	}
}
