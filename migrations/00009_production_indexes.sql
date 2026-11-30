-- +goose Up
-- These indexes support the operational queries used by the storefront and
-- admin console once the catalogue and order tables contain real data.
CREATE INDEX cart_items_sku_lookup ON cart_items (sku_id);
CREATE INDEX orders_status_created ON orders (status, created_at DESC);
CREATE INDEX orders_payment_status_created ON orders (payment_status, created_at DESC);
CREATE INDEX users_role_active ON users (role, is_active);
CREATE INDEX audit_events_created ON audit_events (created_at DESC);

-- Payment providers deliver webhooks more than once. The event ledger gives a
-- future provider adapter one durable idempotency boundary before it mutates
-- an order. No payment provider is enabled by this migration.
CREATE TABLE payment_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    provider text NOT NULL,
    provider_event_id text NOT NULL,
    event_type text NOT NULL,
    order_id bigint REFERENCES orders(id),
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    received_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider, provider_event_id),
    CONSTRAINT payment_events_provider_not_blank CHECK (btrim(provider) <> ''),
    CONSTRAINT payment_events_id_not_blank CHECK (btrim(provider_event_id) <> ''),
    CONSTRAINT payment_events_type_not_blank CHECK (btrim(event_type) <> '')
);
CREATE INDEX payment_events_order ON payment_events (order_id, received_at DESC);

-- +goose Down
DROP INDEX payment_events_order;
DROP TABLE payment_events;
DROP INDEX audit_events_created;
DROP INDEX users_role_active;
DROP INDEX orders_payment_status_created;
DROP INDEX orders_status_created;
DROP INDEX cart_items_sku_lookup;
