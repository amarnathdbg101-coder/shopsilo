-- 000048_inventory_consistency_guards.up.sql
-- Enforce strict inventory consistency at the database level so stock can never
-- go negative or drop below reserved_quantity, even under concurrent multi-device writes.

-- 1. Sanitize any pre-existing inconsistent rows before adding constraints
UPDATE inventory
SET quantity = GREATEST(0, quantity),
    reserved_quantity = GREATEST(0, LEAST(reserved_quantity, GREATEST(0, quantity))),
    updated_at = NOW()
WHERE quantity < 0
   OR reserved_quantity < 0
   OR reserved_quantity > quantity;

-- 2. Add idempotent CHECK constraints on inventory
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_inventory_quantity_non_negative') THEN
        ALTER TABLE inventory ADD CONSTRAINT chk_inventory_quantity_non_negative CHECK (quantity >= 0);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_inventory_reserved_non_negative') THEN
        ALTER TABLE inventory ADD CONSTRAINT chk_inventory_reserved_non_negative CHECK (reserved_quantity >= 0);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_inventory_quantity_gte_reserved') THEN
        ALTER TABLE inventory ADD CONSTRAINT chk_inventory_quantity_gte_reserved CHECK (quantity >= reserved_quantity);
    END IF;
END $$;
