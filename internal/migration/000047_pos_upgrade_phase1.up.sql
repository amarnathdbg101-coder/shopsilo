-- 000047_pos_upgrade_phase1.up.sql
-- Phase 1 POS Billing Upgrade:
-- 1. Idempotency key on pos_bills (duplicate bill / double-tap protection)
-- 2. Decimal / loose quantity support (NUMERIC(10,3)) on pos_bill_items & inventory
-- 3. Shop GST mode (non_gst vs regular) & GSTIN
-- 4. Product GST slab, HSN, tax-inclusive flag, Multi-Unit (pack_unit, pack_size, pack_price),
--    Mandi reorder memory (default_reorder_packs), track_expiry, and Quick-POS pin flag
-- 5. Credit Note redemption tracking on product_returns

-- 1. Shops: GST Mode & GSTIN (upi_id already exists from 000013)
ALTER TABLE shops ADD COLUMN IF NOT EXISTS gst_mode VARCHAR(20) NOT NULL DEFAULT 'non_gst';
ALTER TABLE shops ADD COLUMN IF NOT EXISTS gstin VARCHAR(20) NOT NULL DEFAULT '';

-- 2. Products: GST, HSN, Multi-Unit/UOM, Mandi Reorder Memory, Expiry & Quick-POS
ALTER TABLE products ADD COLUMN IF NOT EXISTS gst_rate NUMERIC(5, 2) NOT NULL DEFAULT 0.00;
ALTER TABLE products ADD COLUMN IF NOT EXISTS hsn_code VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE products ADD COLUMN IF NOT EXISTS is_tax_inclusive BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE products ADD COLUMN IF NOT EXISTS base_unit VARCHAR(20) NOT NULL DEFAULT 'pcs';
ALTER TABLE products ADD COLUMN IF NOT EXISTS pack_unit VARCHAR(30) NOT NULL DEFAULT '';
ALTER TABLE products ADD COLUMN IF NOT EXISTS pack_size NUMERIC(10, 3) NOT NULL DEFAULT 1;
ALTER TABLE products ADD COLUMN IF NOT EXISTS pack_price NUMERIC(10, 2) NOT NULL DEFAULT 0.00;
ALTER TABLE products ADD COLUMN IF NOT EXISTS default_reorder_packs NUMERIC(10, 3) NOT NULL DEFAULT 0;
ALTER TABLE products ADD COLUMN IF NOT EXISTS track_expiry BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE products ADD COLUMN IF NOT EXISTS is_quick_pos BOOLEAN NOT NULL DEFAULT false;

-- 3. POS Bills: Idempotency, GST Tax Totals, Credit Note Redemption & MRP Savings
ALTER TABLE pos_bills ADD COLUMN IF NOT EXISTS idempotency_key VARCHAR(100);
ALTER TABLE pos_bills ADD COLUMN IF NOT EXISTS tax_amount DECIMAL(10, 2) NOT NULL DEFAULT 0.00;
ALTER TABLE pos_bills ADD COLUMN IF NOT EXISTS cgst_amount DECIMAL(10, 2) NOT NULL DEFAULT 0.00;
ALTER TABLE pos_bills ADD COLUMN IF NOT EXISTS sgst_amount DECIMAL(10, 2) NOT NULL DEFAULT 0.00;
ALTER TABLE pos_bills ADD COLUMN IF NOT EXISTS credit_note_code VARCHAR(50) NOT NULL DEFAULT '';
ALTER TABLE pos_bills ADD COLUMN IF NOT EXISTS credit_note_amount DECIMAL(10, 2) NOT NULL DEFAULT 0.00;
ALTER TABLE pos_bills ADD COLUMN IF NOT EXISTS total_savings DECIMAL(10, 2) NOT NULL DEFAULT 0.00;

CREATE UNIQUE INDEX IF NOT EXISTS idx_pos_bills_shop_idempotency
    ON pos_bills(shop_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL AND idempotency_key <> '';

-- 4. POS Bill Items: Decimal Quantity + Tax/HSN/Savings breakdown
ALTER TABLE pos_bill_items ALTER COLUMN quantity TYPE NUMERIC(10, 3) USING quantity::NUMERIC(10, 3);
ALTER TABLE pos_bill_items ALTER COLUMN returned_quantity TYPE NUMERIC(10, 3) USING returned_quantity::NUMERIC(10, 3);
ALTER TABLE pos_bill_items ADD COLUMN IF NOT EXISTS unit_label VARCHAR(20) NOT NULL DEFAULT 'pcs';
ALTER TABLE pos_bill_items ADD COLUMN IF NOT EXISTS gst_rate NUMERIC(5, 2) NOT NULL DEFAULT 0.00;
ALTER TABLE pos_bill_items ADD COLUMN IF NOT EXISTS hsn_code VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE pos_bill_items ADD COLUMN IF NOT EXISTS tax_amount DECIMAL(10, 2) NOT NULL DEFAULT 0.00;
ALTER TABLE pos_bill_items ADD COLUMN IF NOT EXISTS mrp_savings DECIMAL(10, 2) NOT NULL DEFAULT 0.00;

-- 5. Inventory: Decimal Quantity support (e.g. 0.250 kg, 1.500 L)
ALTER TABLE inventory ALTER COLUMN quantity TYPE NUMERIC(10, 3) USING quantity::NUMERIC(10, 3);
ALTER TABLE inventory ALTER COLUMN reserved_quantity TYPE NUMERIC(10, 3) USING reserved_quantity::NUMERIC(10, 3);
ALTER TABLE inventory ALTER COLUMN low_stock_threshold TYPE NUMERIC(10, 3) USING low_stock_threshold::NUMERIC(10, 3);

-- 6. Product Returns: Credit Note Redemption Tracking
ALTER TABLE product_returns ADD COLUMN IF NOT EXISTS is_redeemed BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE product_returns ADD COLUMN IF NOT EXISTS redeemed_amount DECIMAL(10, 2) NOT NULL DEFAULT 0.00;
ALTER TABLE product_returns ADD COLUMN IF NOT EXISTS redeemed_bill_id UUID REFERENCES pos_bills(id) ON DELETE SET NULL;
ALTER TABLE product_returns ADD COLUMN IF NOT EXISTS redeemed_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_product_returns_credit_note
    ON product_returns(shop_id, credit_note_code)
    WHERE credit_note_code IS NOT NULL AND credit_note_code <> '';

CREATE INDEX IF NOT EXISTS idx_products_shop_missing_cost
    ON products(shop_id)
    WHERE is_active = true AND COALESCE(cost_price, 0) <= 0;
