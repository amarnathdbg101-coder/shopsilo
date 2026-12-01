-- 000047_pos_upgrade_phase1.down.sql
DROP INDEX IF EXISTS idx_products_shop_missing_cost;
DROP INDEX IF EXISTS idx_product_returns_credit_note;
DROP INDEX IF EXISTS idx_pos_bills_shop_idempotency;

ALTER TABLE product_returns DROP COLUMN IF EXISTS redeemed_at;
ALTER TABLE product_returns DROP COLUMN IF EXISTS redeemed_bill_id;
ALTER TABLE product_returns DROP COLUMN IF EXISTS redeemed_amount;
ALTER TABLE product_returns DROP COLUMN IF EXISTS is_redeemed;

ALTER TABLE pos_bill_items DROP COLUMN IF EXISTS mrp_savings;
ALTER TABLE pos_bill_items DROP COLUMN IF EXISTS tax_amount;
ALTER TABLE pos_bill_items DROP COLUMN IF EXISTS hsn_code;
ALTER TABLE pos_bill_items DROP COLUMN IF EXISTS gst_rate;
ALTER TABLE pos_bill_items DROP COLUMN IF EXISTS unit_label;

ALTER TABLE pos_bills DROP COLUMN IF EXISTS total_savings;
ALTER TABLE pos_bills DROP COLUMN IF EXISTS credit_note_amount;
ALTER TABLE pos_bills DROP COLUMN IF EXISTS credit_note_code;
ALTER TABLE pos_bills DROP COLUMN IF EXISTS sgst_amount;
ALTER TABLE pos_bills DROP COLUMN IF EXISTS cgst_amount;
ALTER TABLE pos_bills DROP COLUMN IF EXISTS tax_amount;
ALTER TABLE pos_bills DROP COLUMN IF EXISTS idempotency_key;

ALTER TABLE products DROP COLUMN IF EXISTS is_quick_pos;
ALTER TABLE products DROP COLUMN IF EXISTS track_expiry;
ALTER TABLE products DROP COLUMN IF EXISTS default_reorder_packs;
ALTER TABLE products DROP COLUMN IF EXISTS pack_price;
ALTER TABLE products DROP COLUMN IF EXISTS pack_size;
ALTER TABLE products DROP COLUMN IF EXISTS pack_unit;
ALTER TABLE products DROP COLUMN IF EXISTS base_unit;
ALTER TABLE products DROP COLUMN IF EXISTS is_tax_inclusive;
ALTER TABLE products DROP COLUMN IF EXISTS hsn_code;
ALTER TABLE products DROP COLUMN IF EXISTS gst_rate;

ALTER TABLE shops DROP COLUMN IF EXISTS gstin;
ALTER TABLE shops DROP COLUMN IF EXISTS gst_mode;
