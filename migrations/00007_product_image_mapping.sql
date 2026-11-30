-- +goose Up
ALTER TABLE products ADD COLUMN primary_image_filename text;

UPDATE products product
SET primary_image_filename = 'category-' || category.slug || '.png'
FROM categories category
WHERE category.id = product.category_id;

ALTER TABLE products ALTER COLUMN primary_image_filename SET NOT NULL;

ALTER TABLE products ADD CONSTRAINT products_primary_image_filename_format CHECK (
    primary_image_filename ~ '^[a-z0-9]+(?:-[a-z0-9]+)*\.(png|webp|jpg|jpeg)$'
    AND primary_image_filename = lower(primary_image_filename)
    AND primary_image_filename !~ '[/\\]'
);

CREATE INDEX products_primary_image_filename_lookup
    ON products (primary_image_filename);

COMMENT ON COLUMN products.primary_image_filename IS
    'Basename under web/static/images/products; no directory components allowed.';

-- +goose Down
ALTER TABLE products DROP COLUMN primary_image_filename;
