DROP INDEX IF EXISTS idx_reservations_shop_payment_status;
DROP INDEX IF EXISTS idx_reservations_unique_active_upi_ref;

ALTER TABLE reservations
    DROP COLUMN IF EXISTS payment_notes,
    DROP COLUMN IF EXISTS payment_verified_at,
    DROP COLUMN IF EXISTS upi_ref_no,
    DROP COLUMN IF EXISTS payment_status,
    DROP COLUMN IF EXISTS payment_method;
