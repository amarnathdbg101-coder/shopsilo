package services

import (
	"shopMe/internal/handler/model"
	"strings"
	"testing"
)

func TestBuildReservationUPIURL(t *testing.T) {
	urlStr := buildReservationUPIURL("ramstore@okaxis", "Ram Kirana", "RES-1042", 450.5)
	if !strings.HasPrefix(urlStr, "upi://pay?") {
		t.Fatalf("expected upi://pay? prefix, got %s", urlStr)
	}
	if !strings.Contains(urlStr, "pa=ramstore%40okaxis") {
		t.Fatalf("expected encoded UPI ID, got %s", urlStr)
	}
	if !strings.Contains(urlStr, "am=450.50") {
		t.Fatalf("expected formatted amount 450.50, got %s", urlStr)
	}
	if !strings.Contains(urlStr, "cu=INR") {
		t.Fatalf("expected INR currency, got %s", urlStr)
	}
	if !strings.Contains(urlStr, "tn=Order+RES-1042") {
		t.Fatalf("expected order note in tn, got %s", urlStr)
	}
}

func TestPopulateReservationUPI_OnlyForUPIQR(t *testing.T) {
	payAtStore := &model.Reservation{
		ReservationNumber: "RES-1",
		PaymentMethod:     "PAY_AT_STORE",
		ShopUPIID:         "ramstore@okaxis",
		TotalAmount:       200,
	}
	populateReservationUPI(payAtStore)
	if payAtStore.UPIPaymentURL != "" {
		t.Fatalf("expected empty UPIPaymentURL for PAY_AT_STORE, got %s", payAtStore.UPIPaymentURL)
	}

	upiOrder := &model.Reservation{
		ReservationNumber: "RES-2",
		PaymentMethod:     "UPI_QR",
		ShopUPIID:         "ramstore@okaxis",
		TotalAmount:       200,
		Shop:              &model.Shop{Name: "Ram Store"},
	}
	populateReservationUPI(upiOrder)
	if upiOrder.UPIPaymentURL == "" {
		t.Fatal("expected populated UPIPaymentURL for UPI_QR")
	}
}

func TestNormalizeUPIRef(t *testing.T) {
	got, err := normalizeUPIRef(" 4123 4567 8901 ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "412345678901" {
		t.Fatalf("expected 412345678901, got %s", got)
	}

	if _, err := normalizeUPIRef("12345"); err == nil {
		t.Fatal("expected error for short UTR")
	}
	if _, err := normalizeUPIRef("4123-4567-8901"); err == nil {
		t.Fatal("expected error for non-alphanumeric UTR")
	}
}

func TestPopulateReservationUPI_MultiItemPayableNote(t *testing.T) {
	res := &model.Reservation{
		ReservationNumber: "RES-99",
		PaymentMethod:     "UPI_QR",
		ShopUPIID:         "ramstore@okaxis",
		TotalAmount:       20,
		Notes:             "Pickup Token: #123456 | Payable: ₹145.50 (3 items)",
		Shop:              &model.Shop{Name: "Ram Store"},
	}
	populateReservationUPI(res)
	if res.TotalAmount != 145.5 {
		t.Fatalf("expected TotalAmount 145.5, got %v", res.TotalAmount)
	}
	if !strings.Contains(res.UPIPaymentURL, "am=145.50") {
		t.Fatalf("expected am=145.50 in UPIPaymentURL, got %s", res.UPIPaymentURL)
	}
}
