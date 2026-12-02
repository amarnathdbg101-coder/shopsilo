-- 000048_inventory_consistency_guards.down.sql
ALTER TABLE inventory DROP CONSTRAINT IF EXISTS chk_inventory_quantity_gte_reserved;
ALTER TABLE inventory DROP CONSTRAINT IF EXISTS chk_inventory_reserved_non_negative;
ALTER TABLE inventory DROP CONSTRAINT IF EXISTS chk_inventory_quantity_non_negative;
