-- +goose Up
-- Large deterministic fixture set for catalogue, query, pagination, and load testing.
-- These are explicitly synthetic products and must not be presented as real merchandise.

INSERT INTO brands (name, slug, website_url)
VALUES ('Stationery Commerce Demo', 'stationery-commerce-demo', NULL);

INSERT INTO products (category_id, brand_id, name, slug, description, status, published_at)
SELECT
    c.id,
    b.id,
    'Development ' || c.name || ' ' || lpad(n::text, 3, '0'),
    'demo-' || c.slug || '-' || lpad(n::text, 3, '0'),
    'Synthetic development fixture for catalogue and performance testing.',
    'published',
    now()
FROM categories c
CROSS JOIN brands b
CROSS JOIN generate_series(1, 120) n
WHERE b.slug = 'stationery-commerce-demo';

CREATE TEMP TABLE generated_seed_skus (
    product_id bigint,
    sku_code text,
    display_name text,
    variant_signature text,
    price_paise bigint,
    stock integer,
    attributes jsonb
) ON COMMIT DROP;

INSERT INTO generated_seed_skus
SELECT
    p.id,
    'DEV-' || upper(substr(md5(c.slug), 1, 5)) || '-' ||
        lpad(substring(p.slug from '([0-9]+)$'), 3, '0') || '-' ||
        lpad(variant.ordinality::text, 2, '0'),
    'Variant ' || variant.ordinality,
    (
        SELECT string_agg(entry.key || '=' || entry.value, ';' ORDER BY entry.key)
        FROM jsonb_each_text(variant.attributes) entry
    ),
    1500 + (substring(p.slug from '([0-9]+)$')::integer * 37 + variant.ordinality * 113) % 98500,
    5 + (substring(p.slug from '([0-9]+)$')::integer * 11 + variant.ordinality * 17) % 196,
    variant.attributes
FROM products p
JOIN categories c ON c.id = p.category_id
CROSS JOIN LATERAL jsonb_array_elements(
    CASE c.slug
        WHEN 'pens' THEN '[
            {"ink_colour":"blue","tip_size":"0_5"},
            {"ink_colour":"black","tip_size":"0_5"},
            {"ink_colour":"red","tip_size":"0_5"},
            {"ink_colour":"blue","tip_size":"0_7"},
            {"ink_colour":"black","tip_size":"0_7"},
            {"ink_colour":"green","tip_size":"1_0"}
        ]'::jsonb
        WHEN 'pencils' THEN '[
            {"lead_grade":"hb","pack_size":"1"},
            {"lead_grade":"hb","pack_size":"10"},
            {"lead_grade":"2b","pack_size":"1"},
            {"lead_grade":"2b","pack_size":"10"},
            {"lead_grade":"assorted","pack_size":"12"}
        ]'::jsonb
        WHEN 'markers-highlighters' THEN '[
            {"ink_colour":"blue","tip_size":"1_0"},
            {"ink_colour":"black","tip_size":"1_0"},
            {"ink_colour":"red","tip_size":"1_0"},
            {"ink_colour":"green","tip_size":"1_0"},
            {"ink_colour":"green","pack_size":"5"}
        ]'::jsonb
        WHEN 'notebooks' THEN '[
            {"paper_size":"a4","ruling":"single_line","page_count":"160"},
            {"paper_size":"a4","ruling":"unruled","page_count":"100"},
            {"paper_size":"a5","ruling":"single_line","page_count":"160"},
            {"paper_size":"a5","ruling":"square","page_count":"200"},
            {"paper_size":"long","ruling":"single_line","page_count":"200"},
            {"paper_size":"long","ruling":"unruled","page_count":"100"}
        ]'::jsonb
        WHEN 'refills-ink' THEN '[
            {"ink_colour":"blue","tip_size":"0_5"},
            {"ink_colour":"black","tip_size":"0_5"},
            {"ink_colour":"red","tip_size":"0_7"},
            {"ink_colour":"blue","capacity":"15"},
            {"ink_colour":"black","capacity":"50"}
        ]'::jsonb
        WHEN 'erasers' THEN '[
            {"pack_size":"1"}, {"pack_size":"5"}, {"pack_size":"10"}
        ]'::jsonb
        WHEN 'sharpeners' THEN '[
            {"body_colour":"blue"}, {"body_colour":"black"},
            {"body_colour":"red"}, {"body_colour":"green"},
            {"body_colour":"assorted"}
        ]'::jsonb
        WHEN 'art-supplies' THEN '[
            {"colour_count":"12","pack_size":"1"},
            {"colour_count":"24","pack_size":"1"},
            {"colour_count":"12","pack_size":"5"},
            {"colour_count":"24","pack_size":"5"}
        ]'::jsonb
        WHEN 'adhesives' THEN '[
            {"capacity":"5"}, {"capacity":"15"}, {"capacity":"50"}
        ]'::jsonb
        WHEN 'desk-accessories' THEN '[
            {"body_colour":"blue"}, {"body_colour":"black"},
            {"body_colour":"red"}, {"body_colour":"green"},
            {"body_colour":"assorted"}
        ]'::jsonb
    END
) WITH ORDINALITY AS variant(attributes, ordinality)
WHERE p.slug LIKE 'demo-' || c.slug || '-%';

INSERT INTO skus (product_id, sku_code, display_name, variant_signature)
SELECT product_id, sku_code, display_name, variant_signature
FROM generated_seed_skus;

INSERT INTO sku_attribute_values (sku_id, attribute_definition_id, option_id)
SELECT sku.id, definition.id, option.id
FROM generated_seed_skus seed
JOIN skus sku ON sku.sku_code = seed.sku_code
CROSS JOIN LATERAL jsonb_each_text(seed.attributes) attribute(attribute_code, option_code)
JOIN attribute_definitions definition ON definition.code = attribute.attribute_code
JOIN attribute_options option
    ON option.attribute_definition_id = definition.id
    AND option.code = attribute.option_code;

INSERT INTO sku_prices (sku_id, currency, amount_minor)
SELECT sku.id, 'INR', seed.price_paise
FROM generated_seed_skus seed
JOIN skus sku ON sku.sku_code = seed.sku_code;

INSERT INTO inventory_stock (sku_id, on_hand)
SELECT sku.id, seed.stock
FROM generated_seed_skus seed
JOIN skus sku ON sku.sku_code = seed.sku_code;

-- +goose Down
DELETE FROM products
WHERE brand_id = (SELECT id FROM brands WHERE slug = 'stationery-commerce-demo');
DELETE FROM brands WHERE slug = 'stationery-commerce-demo';
