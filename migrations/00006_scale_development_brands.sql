-- +goose Up
-- Add synthetic brands for brand filtering, aggregation, and pagination tests.

INSERT INTO brands (name, slug)
SELECT
    'Development Brand ' || lpad(n::text, 3, '0'),
    'development-brand-' || lpad(n::text, 3, '0')
FROM generate_series(1, 135) n;

WITH ranked_brands AS (
    SELECT id, row_number() OVER (ORDER BY slug) AS position
    FROM brands
    WHERE slug = 'stationery-commerce-demo'
       OR slug LIKE 'development-brand-%'
), ranked_products AS (
    SELECT id, row_number() OVER (ORDER BY id) AS position
    FROM products
    WHERE slug LIKE 'demo-%'
), assignments AS (
    SELECT product.id AS product_id, brand.id AS brand_id
    FROM ranked_products product
    JOIN ranked_brands brand
      ON brand.position = ((product.position - 1) % 136) + 1
)
UPDATE products product
SET brand_id = assignments.brand_id,
    updated_at = now()
FROM assignments
WHERE product.id = assignments.product_id;

-- +goose Down
UPDATE products
SET brand_id = (SELECT id FROM brands WHERE slug = 'stationery-commerce-demo'),
    updated_at = now()
WHERE slug LIKE 'demo-%';

DELETE FROM brands WHERE slug LIKE 'development-brand-%';
