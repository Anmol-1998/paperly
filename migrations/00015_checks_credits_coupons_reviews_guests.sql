-- +goose Up
-- When the payment provider was last asked about an order's payment. It is first
-- set when the payment is started, because nothing can be paid before that.
ALTER TABLE orders ADD COLUMN payment_checked_at timestamptz;
CREATE INDEX orders_payment_check ON orders (payment_checked_at)
    WHERE provider_order_id IS NOT NULL AND payment_status IN ('pending', 'failed');

CREATE TABLE credit_note_counters (
    financial_year text PRIMARY KEY,
    last_number integer NOT NULL
);
-- One credit note takes back one whole invoice. The document is a snapshot.
CREATE TABLE credit_notes (
    order_id bigint PRIMARY KEY REFERENCES invoices(order_id) ON DELETE RESTRICT,
    number text NOT NULL UNIQUE,
    document jsonb NOT NULL,
    issued_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE coupons (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code text NOT NULL UNIQUE CHECK (code ~ '^[A-Z0-9]{3,20}$'),
    percent integer CHECK (percent BETWEEN 1 AND 90),
    amount_minor bigint CHECK (amount_minor > 0),
    min_subtotal_minor bigint NOT NULL DEFAULT 0 CHECK (min_subtotal_minor >= 0),
    max_uses integer CHECK (max_uses > 0),
    last_day date,
    is_active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT coupons_one_kind CHECK ((percent IS NULL) <> (amount_minor IS NULL))
);
ALTER TABLE carts ADD COLUMN coupon_code text NOT NULL DEFAULT '';
ALTER TABLE orders
    ADD COLUMN coupon_code text NOT NULL DEFAULT '',
    ADD COLUMN discount_minor bigint NOT NULL DEFAULT 0;
ALTER TABLE orders DROP CONSTRAINT orders_amounts;
ALTER TABLE orders ADD CONSTRAINT orders_amounts
    CHECK (subtotal_minor >= 0 AND shipping_minor >= 0 AND discount_minor BETWEEN 0 AND subtotal_minor
        AND total_minor = subtotal_minor + shipping_minor - discount_minor);
CREATE INDEX orders_coupon ON orders (coupon_code) WHERE coupon_code <> '';

CREATE TABLE reviews (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    product_id bigint NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    rating integer NOT NULL CHECK (rating BETWEEN 1 AND 5),
    comment text NOT NULL DEFAULT '',
    author text NOT NULL,
    status text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting', 'shown', 'hidden')),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (product_id, user_id)
);

-- A guest is a customer without a password. Their orders move to a real account
-- when they make one or sign in.
ALTER TABLE users ADD COLUMN is_guest boolean NOT NULL DEFAULT false;
CREATE INDEX users_guests ON users (created_at) WHERE is_guest;
ALTER TABLE orders
    ADD COLUMN contact_email text NOT NULL DEFAULT '',
    ADD COLUMN guest_key text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE orders DROP COLUMN guest_key, DROP COLUMN contact_email;
UPDATE users SET is_active = false WHERE is_guest;
DROP INDEX users_guests;
ALTER TABLE users DROP COLUMN is_guest;
DROP TABLE reviews;
DROP INDEX orders_coupon;
ALTER TABLE orders DROP CONSTRAINT orders_amounts;
-- Without a discount column, the discount is taken off the item total.
UPDATE orders SET subtotal_minor = subtotal_minor - discount_minor;
ALTER TABLE orders ADD CONSTRAINT orders_amounts
    CHECK (subtotal_minor >= 0 AND shipping_minor >= 0 AND total_minor = subtotal_minor + shipping_minor);
ALTER TABLE orders DROP COLUMN discount_minor, DROP COLUMN coupon_code;
ALTER TABLE carts DROP COLUMN coupon_code;
DROP TABLE coupons;
DROP TABLE credit_notes;
DROP TABLE credit_note_counters;
DROP INDEX orders_payment_check;
ALTER TABLE orders DROP COLUMN payment_checked_at;
