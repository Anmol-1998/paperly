-- +goose Up
CREATE EXTENSION IF NOT EXISTS citext;

CREATE TABLE users (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email citext NOT NULL UNIQUE,
    password_hash text NOT NULL,
    full_name text NOT NULL,
    role text NOT NULL DEFAULT 'customer',
    is_active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_email_not_blank CHECK (btrim(email::text) <> ''),
    CONSTRAINT users_name_not_blank CHECK (btrim(full_name) <> ''),
    CONSTRAINT users_role CHECK (role IN ('customer', 'admin'))
);

CREATE TABLE user_sessions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE,
    csrf_token text NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    user_agent text NOT NULL DEFAULT '',
    ip_address inet
);
CREATE INDEX user_sessions_expiry ON user_sessions (expires_at);

CREATE TABLE carts (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id bigint NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE cart_items (
    cart_id bigint NOT NULL REFERENCES carts(id) ON DELETE CASCADE,
    sku_id bigint NOT NULL REFERENCES skus(id) ON DELETE CASCADE,
    quantity integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (cart_id, sku_id),
    CONSTRAINT cart_items_quantity CHECK (quantity BETWEEN 1 AND 99)
);

CREATE TABLE orders (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    order_number text NOT NULL UNIQUE,
    user_id bigint NOT NULL REFERENCES users(id),
    status text NOT NULL DEFAULT 'placed',
    payment_status text NOT NULL DEFAULT 'pending',
    currency char(3) NOT NULL DEFAULT 'INR',
    subtotal_minor bigint NOT NULL,
    shipping_minor bigint NOT NULL DEFAULT 0,
    total_minor bigint NOT NULL,
    shipping_name text NOT NULL,
    shipping_phone text NOT NULL,
    shipping_address text NOT NULL,
    idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, idempotency_key),
    CONSTRAINT orders_status CHECK (status IN ('placed', 'processing', 'shipped', 'delivered', 'cancelled')),
    CONSTRAINT orders_payment_status CHECK (payment_status IN ('pending', 'paid', 'failed', 'refunded')),
    CONSTRAINT orders_amounts CHECK (subtotal_minor >= 0 AND shipping_minor >= 0 AND total_minor = subtotal_minor + shipping_minor),
    CONSTRAINT orders_shipping_not_blank CHECK (btrim(shipping_name) <> '' AND btrim(shipping_phone) <> '' AND btrim(shipping_address) <> '')
);
CREATE INDEX orders_user_created ON orders (user_id, created_at DESC);

CREATE TABLE order_items (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    order_id bigint NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    sku_id bigint NOT NULL REFERENCES skus(id),
    sku_code text NOT NULL,
    product_name text NOT NULL,
    variant_name text NOT NULL,
    unit_price_minor bigint NOT NULL,
    quantity integer NOT NULL,
    line_total_minor bigint NOT NULL,
    CONSTRAINT order_items_quantity CHECK (quantity > 0),
    CONSTRAINT order_items_amounts CHECK (unit_price_minor > 0 AND line_total_minor = unit_price_minor * quantity)
);

CREATE TABLE audit_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_user_id bigint REFERENCES users(id),
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id bigint,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_events_entity ON audit_events (entity_type, entity_id, created_at DESC);

-- +goose Down
DROP TABLE audit_events;
DROP TABLE order_items;
DROP TABLE orders;
DROP TABLE cart_items;
DROP TABLE carts;
DROP TABLE user_sessions;
DROP TABLE users;
