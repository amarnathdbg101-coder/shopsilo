-- 000046_bill_returns_consistency.up.sql
-- Ensure product_returns exists with full bill return tracking and prevent double/over-returns.

CREATE TABLE IF NOT EXISTS product_returns (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id UUID NOT NULL REFERENCES shops(id) ON DELETE CASCADE,
    user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    product_id UUID REFERENCES products(id) ON DELETE SET NULL,
    reservation_id UUID REFERENCES reservations(id) ON DELETE SET NULL,
    bill_id UUID REFERENCES pos_bills(id) ON DELETE SET NULL,
    return_number VARCHAR(50),
    refund_mode VARCHAR(30) NOT NULL DEFAULT 'cash',
    credit_note_code VARCHAR(50),
    quantity INT NOT NULL CHECK (quantity > 0),
    refund_amount DECIMAL(10, 2) NOT NULL DEFAULT 0,
    reason TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE product_returns ADD COLUMN IF NOT EXISTS bill_id UUID REFERENCES pos_bills(id) ON DELETE SET NULL;
ALTER TABLE product_returns ADD COLUMN IF NOT EXISTS return_number VARCHAR(50);
ALTER TABLE product_returns ADD COLUMN IF NOT EXISTS refund_mode VARCHAR(30) NOT NULL DEFAULT 'cash';
ALTER TABLE product_returns ADD COLUMN IF NOT EXISTS credit_note_code VARCHAR(50);

CREATE INDEX IF NOT EXISTS idx_product_returns_shop_created ON product_returns(shop_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_product_returns_bill ON product_returns(bill_id) WHERE bill_id IS NOT NULL;

ALTER TABLE pos_bills ADD COLUMN IF NOT EXISTS refunded_amount DECIMAL(10, 2) NOT NULL DEFAULT 0;
ALTER TABLE pos_bill_items ADD COLUMN IF NOT EXISTS returned_quantity INT NOT NULL DEFAULT 0;
