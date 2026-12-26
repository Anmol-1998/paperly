-- +goose Up
-- Shop identity that an administrator can change without a deployment.
CREATE TABLE shop_settings (
    key text PRIMARY KEY,
    value text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE media (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    content_type text NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png')),
    content bytea NOT NULL,
    created_by bigint REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE products
    ADD COLUMN image_media_id bigint REFERENCES media(id) ON DELETE SET NULL,
    ADD COLUMN personalisable boolean NOT NULL DEFAULT false;
ALTER TABLE products DROP CONSTRAINT products_primary_image_filename_format;
ALTER TABLE products ADD CONSTRAINT products_primary_image_filename_format CHECK (
    primary_image_filename ~ '^[a-z0-9]+(?:-[a-z0-9]+)*\.(png|webp|jpg|jpeg|svg)$');

-- The same item can be ordered with different printed names.
ALTER TABLE cart_items ADD COLUMN print_name text NOT NULL DEFAULT '' CHECK (char_length(print_name) <= 12);
ALTER TABLE cart_items DROP CONSTRAINT cart_items_pkey;
ALTER TABLE cart_items ADD PRIMARY KEY (cart_id, sku_id, print_name);
ALTER TABLE order_items ADD COLUMN print_name text NOT NULL DEFAULT '';

CREATE TABLE feedback (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id bigint REFERENCES users(id) ON DELETE SET NULL,
    email text NOT NULL,
    rating integer NOT NULL CHECK (rating BETWEEN 1 AND 5),
    comment text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX feedback_created ON feedback (created_at DESC);

INSERT INTO categories (name, slug) VALUES ('Pouches', 'pouches'), ('Diaries', 'diaries'), ('Kits', 'kits')
ON CONFLICT DO NOTHING;
INSERT INTO brands (name, slug) VALUES ('House range', 'house-range') ON CONFLICT DO NOTHING;

-- Sample products. The demo- prefix lets production setup remove them.
CREATE TEMP TABLE kids (category text, name text, image text, price bigint) ON COMMIT DROP;
INSERT INTO kids VALUES
    ('pouches', 'Heart Pouch', 'heart-pouch', 29900), ('pouches', 'Rainbow Pouch', 'rainbow-pouch', 39900),
    ('pouches', 'Stand-up Pouch', 'stand-up-pouch', 44900), ('pouches', 'Unicorn 3D Pouch', 'unicorn-3d-pouch', 34900),
    ('diaries', 'Heart Diary', 'heart-diary', 27900), ('diaries', 'Rainbow Notebook', 'rainbow-notebook', 17900),
    ('diaries', 'Starry Diary', 'starry-diary', 32900), ('diaries', 'Unicorn Diary', 'unicorn-diary', 29900),
    ('kits', 'Birthday Gift Kit', 'birthday-gift-kit', 49900), ('kits', 'Big Colour Kit', 'big-colour-kit', 89900),
    ('kits', 'School Starter Kit', 'school-starter-kit', 59900);
INSERT INTO products (category_id, brand_id, name, slug, description, status, published_at, primary_image_filename, personalisable)
SELECT c.id, b.id, k.name, 'demo-' || k.image, 'Sample product. Replace the name, price, description and picture with your own.',
       'published', now(), k.image || '.svg', k.category <> 'kits'
FROM kids k JOIN categories c ON c.slug = k.category JOIN brands b ON b.slug = 'house-range';
INSERT INTO skus (product_id, sku_code, display_name, variant_signature)
SELECT p.id, 'DEMO-' || upper(k.image), 'Standard', 'default' FROM kids k JOIN products p ON p.slug = 'demo-' || k.image;
INSERT INTO sku_prices (sku_id, amount_minor)
SELECT s.id, k.price FROM kids k JOIN skus s ON s.sku_code = 'DEMO-' || upper(k.image);
INSERT INTO inventory_stock (sku_id, on_hand)
SELECT s.id, 40 FROM kids k JOIN skus s ON s.sku_code = 'DEMO-' || upper(k.image);

-- +goose Down
DELETE FROM products WHERE primary_image_filename LIKE '%.svg' AND slug LIKE 'demo-%';
UPDATE products SET primary_image_filename = 'category-pens.png' WHERE primary_image_filename LIKE '%.svg';
DELETE FROM categories c WHERE slug IN ('pouches', 'diaries', 'kits') AND NOT EXISTS (SELECT 1 FROM products p WHERE p.category_id = c.id);
DELETE FROM brands b WHERE slug = 'house-range' AND NOT EXISTS (SELECT 1 FROM products p WHERE p.brand_id = b.id);
DROP TABLE feedback;
ALTER TABLE order_items DROP COLUMN print_name;
DELETE FROM cart_items a USING cart_items b WHERE a.cart_id = b.cart_id AND a.sku_id = b.sku_id AND a.print_name > b.print_name;
ALTER TABLE cart_items DROP CONSTRAINT cart_items_pkey;
ALTER TABLE cart_items DROP COLUMN print_name;
ALTER TABLE cart_items ADD PRIMARY KEY (cart_id, sku_id);
ALTER TABLE products DROP CONSTRAINT products_primary_image_filename_format;
ALTER TABLE products ADD CONSTRAINT products_primary_image_filename_format CHECK (
    primary_image_filename ~ '^[a-z0-9]+(?:-[a-z0-9]+)*\.(png|webp|jpg|jpeg)$'
    AND primary_image_filename = lower(primary_image_filename)
    AND primary_image_filename !~ '[/\\]');
ALTER TABLE products DROP COLUMN personalisable, DROP COLUMN image_media_id;
DROP TABLE media;
DROP TABLE shop_settings;
