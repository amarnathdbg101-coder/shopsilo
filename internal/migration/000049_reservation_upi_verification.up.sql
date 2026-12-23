-- Migration: Add Shop UPI QR + UTR verification fields to reservations
ALTER TABLE reservations
    ADD COLUMN IF NOT EXISTS payment_method VARCHAR(32) NOT NULL DEFAULT 'PAY_AT_STORE',
    ADD COLUMN IF NOT EXISTS payment_status VARCHAR(32) NOT NULL DEFAULT 'UNPAID',
    ADD COLUMN IF NOT EXISTS upi_ref_no VARCHAR(64) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS payment_verified_at TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS payment_notes TEXT NOT NULL DEFAULT '';

-- Prevent duplicate UTR submission across active/verified reservations
CREATE UNIQUE INDEX IF NOT EXISTS idx_reservations_unique_active_upi_ref
    ON reservations (upi_ref_no)
    WHERE payment_status IN ('PENDING_VERIFICATION', 'VERIFIED')
      AND upi_ref_no <> '';

CREATE INDEX IF NOT EXISTS idx_reservations_shop_payment_status
    ON reservations (shop_id, payment_status, created_at DESC);
