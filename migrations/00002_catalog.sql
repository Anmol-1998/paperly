-- +goose Up
CREATE TABLE brands (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL,
    slug text NOT NULL UNIQUE,
    website_url text,
    is_active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT brands_name_not_blank CHECK (btrim(name) <> ''),
    CONSTRAINT brands_slug_format CHECK (slug ~ '^[a-z0-9]+(?:-[a-z0-9]+)*$')
);

CREATE TABLE categories (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    parent_id bigint REFERENCES categories(id),
    name text NOT NULL,
    slug text NOT NULL UNIQUE,
    is_active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT categories_name_not_blank CHECK (btrim(name) <> ''),
    CONSTRAINT categories_slug_format CHECK (slug ~ '^[a-z0-9]+(?:-[a-z0-9]+)*$')
);

CREATE TABLE attribute_definitions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code text NOT NULL UNIQUE,
    name text NOT NULL,
    data_type text NOT NULL,
    unit text,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT attribute_definitions_code_format CHECK (code ~ '^[a-z][a-z0-9_]*$'),
    CONSTRAINT attribute_definitions_type CHECK (data_type IN ('option', 'text', 'integer', 'decimal', 'boolean'))
);

CREATE TABLE attribute_options (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    attribute_definition_id bigint NOT NULL REFERENCES attribute_definitions(id) ON DELETE CASCADE,
    code text NOT NULL,
    label text NOT NULL,
    sort_order integer NOT NULL DEFAULT 0,
    UNIQUE (attribute_definition_id, code),
    UNIQUE (id, attribute_definition_id),
    CONSTRAINT attribute_options_code_format CHECK (code ~ '^[a-z0-9]+(?:_[a-z0-9]+)*$'),
    CONSTRAINT attribute_options_label_not_blank CHECK (btrim(label) <> '')
);

CREATE TABLE category_attributes (
    category_id bigint NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
    attribute_definition_id bigint NOT NULL REFERENCES attribute_definitions(id) ON DELETE RESTRICT,
    applies_to text NOT NULL,
    is_required boolean NOT NULL DEFAULT false,
    is_filterable boolean NOT NULL DEFAULT true,
    sort_order integer NOT NULL DEFAULT 0,
    PRIMARY KEY (category_id, attribute_definition_id),
    CONSTRAINT category_attributes_applies_to CHECK (applies_to IN ('product', 'sku'))
);

CREATE TABLE products (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    category_id bigint NOT NULL REFERENCES categories(id),
    brand_id bigint NOT NULL REFERENCES brands(id),
    name text NOT NULL,
    slug text NOT NULL UNIQUE,
    description text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'draft',
    published_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (brand_id, name),
    CONSTRAINT products_name_not_blank CHECK (btrim(name) <> ''),
    CONSTRAINT products_slug_format CHECK (slug ~ '^[a-z0-9]+(?:-[a-z0-9]+)*$'),
    CONSTRAINT products_status CHECK (status IN ('draft', 'published', 'archived')),
    CONSTRAINT products_publication_state CHECK (
        (status = 'published' AND published_at IS NOT NULL)
        OR (status <> 'published' AND published_at IS NULL)
    )
);

CREATE TABLE product_attribute_values (
    product_id bigint NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    attribute_definition_id bigint NOT NULL REFERENCES attribute_definitions(id),
    option_id bigint,
    text_value text,
    integer_value bigint,
    decimal_value numeric(12,3),
    boolean_value boolean,
    PRIMARY KEY (product_id, attribute_definition_id),
    FOREIGN KEY (option_id, attribute_definition_id)
        REFERENCES attribute_options(id, attribute_definition_id),
    CONSTRAINT product_attribute_values_exactly_one CHECK (
        num_nonnulls(option_id, text_value, integer_value, decimal_value, boolean_value) = 1
    )
);

CREATE TABLE skus (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    product_id bigint NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    sku_code text NOT NULL UNIQUE,
    display_name text NOT NULL,
    variant_signature text NOT NULL,
    status text NOT NULL DEFAULT 'active',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (product_id, variant_signature),
    CONSTRAINT skus_code_format CHECK (sku_code ~ '^[A-Z0-9]+(?:-[A-Z0-9]+)*$'),
    CONSTRAINT skus_display_name_not_blank CHECK (btrim(display_name) <> ''),
    CONSTRAINT skus_signature_not_blank CHECK (btrim(variant_signature) <> ''),
    CONSTRAINT skus_status CHECK (status IN ('active', 'inactive', 'discontinued'))
);

CREATE TABLE sku_attribute_values (
    sku_id bigint NOT NULL REFERENCES skus(id) ON DELETE CASCADE,
    attribute_definition_id bigint NOT NULL REFERENCES attribute_definitions(id),
    option_id bigint,
    text_value text,
    integer_value bigint,
    decimal_value numeric(12,3),
    boolean_value boolean,
    PRIMARY KEY (sku_id, attribute_definition_id),
    FOREIGN KEY (option_id, attribute_definition_id)
        REFERENCES attribute_options(id, attribute_definition_id),
    CONSTRAINT sku_attribute_values_exactly_one CHECK (
        num_nonnulls(option_id, text_value, integer_value, decimal_value, boolean_value) = 1
    )
);

CREATE TABLE sku_prices (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sku_id bigint NOT NULL REFERENCES skus(id) ON DELETE CASCADE,
    currency char(3) NOT NULL DEFAULT 'INR',
    amount_minor bigint NOT NULL,
    valid_from timestamptz NOT NULL DEFAULT now(),
    valid_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT sku_prices_positive CHECK (amount_minor > 0),
    CONSTRAINT sku_prices_valid_period CHECK (valid_until IS NULL OR valid_until > valid_from)
);

CREATE UNIQUE INDEX sku_prices_one_current_price
    ON sku_prices (sku_id, currency)
    WHERE valid_until IS NULL;

CREATE TABLE inventory_stock (
    sku_id bigint PRIMARY KEY REFERENCES skus(id) ON DELETE CASCADE,
    on_hand integer NOT NULL DEFAULT 0,
    reserved integer NOT NULL DEFAULT 0,
    version bigint NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_stock_nonnegative CHECK (on_hand >= 0 AND reserved >= 0),
    CONSTRAINT inventory_stock_reservations_valid CHECK (reserved <= on_hand)
);

CREATE INDEX products_catalogue_lookup ON products (category_id, brand_id, status);
CREATE INDEX skus_product_status_lookup ON skus (product_id, status);
CREATE INDEX sku_attribute_filter_lookup ON sku_attribute_values (attribute_definition_id, option_id, sku_id);

-- +goose Down
DROP TABLE inventory_stock;
DROP TABLE sku_prices;
DROP TABLE sku_attribute_values;
DROP TABLE skus;
DROP TABLE product_attribute_values;
DROP TABLE products;
DROP TABLE category_attributes;
DROP TABLE attribute_options;
DROP TABLE attribute_definitions;
DROP TABLE categories;
DROP TABLE brands;
