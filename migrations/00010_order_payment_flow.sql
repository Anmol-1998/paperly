-- +goose Up
-- Online payment is the default. Cash on delivery (COD) is only available on an
-- order after an administrator approves it.
ALTER TABLE orders
    ADD COLUMN payment_method text NOT NULL DEFAULT 'online',
    ADD COLUMN cod_request text NOT NULL DEFAULT 'none',
    ADD COLUMN courier_tracking text NOT NULL DEFAULT '',
    ADD CONSTRAINT orders_payment_method CHECK (payment_method IN ('online', 'cod')),
    ADD CONSTRAINT orders_cod_request CHECK (cod_request IN ('none', 'requested', 'approved', 'declined')),
    ADD CONSTRAINT orders_cod_needs_approval CHECK ((payment_method = 'cod') = (cod_request = 'approved'));
ALTER TABLE orders DROP CONSTRAINT orders_status;
ALTER TABLE orders ADD CONSTRAINT orders_status
    CHECK (status IN ('placed', 'processing', 'shipped', 'delivered', 'cancelled', 'returned'));

-- Supports the job that cancels unpaid orders and releases their stock.
CREATE INDEX orders_unpaid_hold ON orders (created_at)
    WHERE status = 'placed' AND payment_status IN ('pending', 'failed') AND payment_method = 'online';

-- +goose Down
DROP INDEX orders_unpaid_hold;
UPDATE orders SET status = 'cancelled' WHERE status = 'returned';
ALTER TABLE orders DROP CONSTRAINT orders_status;
ALTER TABLE orders ADD CONSTRAINT orders_status
    CHECK (status IN ('placed', 'processing', 'shipped', 'delivered', 'cancelled'));
ALTER TABLE orders
    DROP COLUMN courier_tracking,
    DROP COLUMN cod_request,
    DROP COLUMN payment_method;
