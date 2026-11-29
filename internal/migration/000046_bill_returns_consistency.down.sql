-- 000046_bill_returns_consistency.down.sql
ALTER TABLE pos_bill_items DROP COLUMN IF EXISTS returned_quantity;
ALTER TABLE pos_bills DROP COLUMN IF EXISTS refunded_amount;
DROP INDEX IF EXISTS idx_product_returns_bill;
DROP INDEX IF EXISTS idx_product_returns_shop_created;
ALTER TABLE product_returns DROP COLUMN IF EXISTS credit_note_code;
ALTER TABLE product_returns DROP COLUMN IF EXISTS refund_mode;
ALTER TABLE product_returns DROP COLUMN IF EXISTS return_number;
ALTER TABLE product_returns DROP COLUMN IF EXISTS bill_id;
