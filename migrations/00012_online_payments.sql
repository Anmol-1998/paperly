-- +goose Up
ALTER TABLE orders
    ADD COLUMN provider_order_id text UNIQUE,
    ADD COLUMN provider_payment_id text UNIQUE,
    ADD COLUMN provider_refund_id text UNIQUE;

-- +goose Down
ALTER TABLE orders DROP COLUMN provider_refund_id, DROP COLUMN provider_payment_id, DROP COLUMN provider_order_id;
