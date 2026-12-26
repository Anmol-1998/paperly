-- +goose Up
CREATE TABLE companies (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL CHECK (btrim(name) <> ''),
    gstin text NOT NULL UNIQUE CHECK (gstin ~ '^[0-9A-Z]{15}$'),
    phone text NOT NULL,
    status text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting', 'approved', 'declined')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE users ADD COLUMN company_id bigint REFERENCES companies(id);
CREATE INDEX users_company ON users (company_id) WHERE company_id IS NOT NULL;

-- One wholesale price per option, from a minimum quantity.
CREATE TABLE sku_wholesale (
    sku_id bigint PRIMARY KEY REFERENCES skus(id) ON DELETE CASCADE,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    min_quantity integer NOT NULL CHECK (min_quantity BETWEEN 2 AND 5000)
);
ALTER TABLE cart_items DROP CONSTRAINT cart_items_quantity;
ALTER TABLE cart_items ADD CONSTRAINT cart_items_quantity CHECK (quantity BETWEEN 1 AND 5000);

ALTER TABLE products
    ADD COLUMN gst_rate_bp integer CHECK (gst_rate_bp BETWEEN 0 AND 5000),
    ADD COLUMN hsn_code text NOT NULL DEFAULT '' CHECK (hsn_code ~ '^([0-9]{4,8})?$');
COMMENT ON COLUMN products.gst_rate_bp IS 'GST rate in hundredths of a percent. NULL means the shop has not confirmed the rate, so no tax invoice is made.';

ALTER TABLE orders
    ADD COLUMN company_id bigint REFERENCES companies(id),
    ADD COLUMN company_name text NOT NULL DEFAULT '',
    ADD COLUMN buyer_gstin text NOT NULL DEFAULT '',
    ADD COLUMN po_number text NOT NULL DEFAULT '',
    ADD COLUMN shipping_state text NOT NULL DEFAULT '';

CREATE TABLE invoice_counters (
    financial_year text PRIMARY KEY,
    last_number integer NOT NULL
);
-- The document is a snapshot, so later price or address changes never alter it.
CREATE TABLE invoices (
    order_id bigint PRIMARY KEY REFERENCES orders(id) ON DELETE RESTRICT,
    number text NOT NULL UNIQUE,
    document jsonb NOT NULL,
    issued_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE invoices;
DROP TABLE invoice_counters;
ALTER TABLE orders DROP COLUMN shipping_state, DROP COLUMN po_number, DROP COLUMN buyer_gstin, DROP COLUMN company_name, DROP COLUMN company_id;
ALTER TABLE products DROP COLUMN hsn_code, DROP COLUMN gst_rate_bp;
UPDATE cart_items SET quantity = 99 WHERE quantity > 99;
ALTER TABLE cart_items DROP CONSTRAINT cart_items_quantity;
ALTER TABLE cart_items ADD CONSTRAINT cart_items_quantity CHECK (quantity BETWEEN 1 AND 99);
DROP TABLE sku_wholesale;
ALTER TABLE users DROP COLUMN company_id;
DROP TABLE companies;
