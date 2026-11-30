-- +goose Up
-- Representative development catalogue using real brand and product names.
-- Prices and stock are illustrative seed values, not claims about current retail prices.

INSERT INTO brands (name, slug, website_url) VALUES
    ('Apsara', 'apsara', 'https://www.apsara.co.in/'),
    ('Camlin', 'camlin', 'https://www.kokuyocamlin.com/camlin/'),
    ('Cello', 'cello', 'https://www.celloworld.com/'),
    ('Classmate', 'classmate', 'https://www.classmateshop.com/'),
    ('DOMS', 'doms', 'https://domsindia.com/'),
    ('Faber-Castell', 'faber-castell', 'https://www.faber-castell.in/'),
    ('Flair', 'flair', 'https://flairpens.com/'),
    ('Kangaro', 'kangaro', 'https://www.kangaro.com/'),
    ('Luxor', 'luxor', 'https://luxor.in/'),
    ('Nataraj', 'nataraj', 'https://www.natarajpencils.com/'),
    ('Parker', 'parker', 'https://luxorparker.in/'),
    ('Pidilite', 'pidilite', 'https://www.pidilite.com/'),
    ('Pilot', 'pilot', 'https://www.pilotpen.co.in/'),
    ('Post-it', 'post-it', 'https://www.post-it.com/');

INSERT INTO categories (name, slug) VALUES
    ('Pens', 'pens'), ('Pencils', 'pencils'), ('Markers & Highlighters', 'markers-highlighters'),
    ('Notebooks', 'notebooks'), ('Refills & Ink', 'refills-ink'), ('Erasers', 'erasers'),
    ('Sharpeners', 'sharpeners'), ('Art Supplies', 'art-supplies'), ('Adhesives', 'adhesives'),
    ('Desk Accessories', 'desk-accessories');

INSERT INTO attribute_definitions (code, name, data_type, unit) VALUES
    ('ink_colour', 'Ink colour', 'option', NULL), ('body_colour', 'Body colour', 'option', NULL),
    ('tip_size', 'Tip size', 'option', 'mm'), ('nib_size', 'Nib size', 'option', NULL),
    ('lead_grade', 'Lead grade', 'option', NULL), ('lead_size', 'Lead size', 'option', 'mm'),
    ('ruling', 'Ruling', 'option', NULL), ('paper_size', 'Paper size', 'option', NULL),
    ('page_count', 'Page count', 'option', 'pages'), ('pack_size', 'Pack size', 'option', 'pieces'),
    ('colour_count', 'Colour count', 'option', 'colours'), ('capacity', 'Capacity', 'option', 'ml');

INSERT INTO attribute_options (attribute_definition_id, code, label, sort_order)
SELECT d.id, v.code, v.label, v.sort_order
FROM attribute_definitions d
JOIN (VALUES
    ('ink_colour','blue','Blue',1), ('ink_colour','black','Black',2), ('ink_colour','red','Red',3), ('ink_colour','green','Green',4),
    ('body_colour','blue','Blue',1), ('body_colour','black','Black',2), ('body_colour','red','Red',3), ('body_colour','green','Green',4), ('body_colour','assorted','Assorted',5),
    ('tip_size','0_5','0.5 mm',1), ('tip_size','0_7','0.7 mm',2), ('tip_size','1_0','1.0 mm',3),
    ('nib_size','fine','Fine',1), ('nib_size','medium','Medium',2),
    ('lead_grade','hb','HB',1), ('lead_grade','2b','2B',2), ('lead_grade','assorted','Assorted grades',3),
    ('lead_size','0_5','0.5 mm',1), ('lead_size','0_7','0.7 mm',2), ('lead_size','2_0','2.0 mm',3),
    ('ruling','single_line','Single line',1), ('ruling','unruled','Unruled',2), ('ruling','square','Square ruled',3),
    ('paper_size','a4','A4',1), ('paper_size','a5','A5',2), ('paper_size','long','Long',3),
    ('page_count','100','100 pages',1), ('page_count','160','160 pages',2), ('page_count','200','200 pages',3),
    ('pack_size','1','1 piece',1), ('pack_size','5','Pack of 5',2), ('pack_size','10','Pack of 10',3), ('pack_size','12','Pack of 12',4), ('pack_size','24','Pack of 24',5),
    ('colour_count','12','12 colours',1), ('colour_count','24','24 colours',2),
    ('capacity','5','5 ml',1), ('capacity','15','15 ml',2), ('capacity','50','50 ml',3)
) AS v(attribute_code, code, label, sort_order) ON d.code = v.attribute_code;

INSERT INTO category_attributes (category_id, attribute_definition_id, applies_to, is_required, sort_order)
SELECT c.id, d.id, 'sku', true, v.sort_order
FROM (VALUES
    ('pens','ink_colour',1), ('pens','tip_size',2), ('pens','nib_size',3),
    ('pencils','lead_grade',1), ('pencils','pack_size',2), ('pencils','lead_size',3),
    ('markers-highlighters','ink_colour',1), ('markers-highlighters','tip_size',2), ('markers-highlighters','pack_size',3),
    ('notebooks','paper_size',1), ('notebooks','ruling',2), ('notebooks','page_count',3),
    ('refills-ink','ink_colour',1), ('refills-ink','tip_size',2), ('refills-ink','capacity',3),
    ('erasers','pack_size',1), ('sharpeners','body_colour',1),
    ('art-supplies','colour_count',1), ('adhesives','capacity',1), ('desk-accessories','body_colour',1)
) AS v(category_slug, attribute_code, sort_order)
JOIN categories c ON c.slug = v.category_slug
JOIN attribute_definitions d ON d.code = v.attribute_code;

INSERT INTO products (category_id, brand_id, name, slug, description, status, published_at)
SELECT c.id, b.id, v.name, v.slug, v.description, 'published', now()
FROM (VALUES
    ('pens','Flair','V2 Gel Pen','flair-v2-gel-pen','Retractable refillable gel pen.'),
    ('pens','Flair','Writo-meter Jumbo Ball Pen','flair-writo-meter-jumbo','Long-writing ball pen.'),
    ('pens','Cello','Butterflow Ball Pen','cello-butterflow-ball-pen','Smooth-writing ball pen.'),
    ('pens','Pilot','V7 Hi-Tecpoint Roller Pen','pilot-v7-hi-tecpoint','Liquid ink roller pen.'),
    ('pens','Parker','Vector Fountain Pen','parker-vector-fountain-pen','Entry-level fountain pen.'),
    ('pencils','Apsara','Platinum Extra Dark Pencil','apsara-platinum-pencil','Graphite writing pencil.'),
    ('pencils','Nataraj','621 Writing Pencil','nataraj-621-pencil','Everyday graphite pencil.'),
    ('pencils','DOMS','Zoom Ultimate Dark Pencil','doms-zoom-ultimate-dark-pencil','Triangular dark-writing pencil.'),
    ('pencils','Camlin','Grip Pro Mechanical Pencil','camlin-grip-pro-mechanical-pencil','Mechanical pencil with grip.'),
    ('markers-highlighters','Camlin','Whiteboard Marker','camlin-whiteboard-marker','Refillable whiteboard marker.'),
    ('markers-highlighters','Luxor','Highlighter','luxor-highlighter','Chisel-tip text highlighter.'),
    ('markers-highlighters','Faber-Castell','Textliner 48 Highlighter','faber-castell-textliner-48','Text highlighter.'),
    ('notebooks','Classmate','Pulse Notebook','classmate-pulse-notebook','Student notebook.'),
    ('notebooks','Classmate','Longbook','classmate-longbook','Long-format student notebook.'),
    ('notebooks','Camlin','Premio Optipaper Notebook','camlin-premio-optipaper-notebook','Notebook designed for comfortable study.'),
    ('refills-ink','Parker','Quinkflow Ball Pen Refill','parker-quinkflow-refill','Ball pen refill.'),
    ('refills-ink','Camlin','Fountain Pen Ink','camlin-fountain-pen-ink','Bottled fountain pen ink.'),
    ('erasers','Camlin','All Clear Eraser','camlin-all-clear-eraser','Clean-erasing student eraser.'),
    ('erasers','Nataraj','Dust Free Eraser','nataraj-dust-free-eraser','Low-dust eraser.'),
    ('sharpeners','Apsara','Long Point Sharpener','apsara-long-point-sharpener','Long-point pencil sharpener.'),
    ('sharpeners','Camlin','Sharpz Sharpener','camlin-sharpz-sharpener','Compact student sharpener.'),
    ('art-supplies','DOMS','Colour Pencils','doms-colour-pencils','Assorted colour-pencil set.'),
    ('art-supplies','Faber-Castell','Connector Pens','faber-castell-connector-pens','Assorted connector sketch pens.'),
    ('adhesives','Pidilite','Fevistik Glue Stick','pidilite-fevistik-glue-stick','Paper and craft glue stick.'),
    ('desk-accessories','Kangaro','HD-10D Stapler','kangaro-hd-10d-stapler','Compact desktop stapler.'),
    ('desk-accessories','Post-it','Notes 654','post-it-notes-654','Self-stick memo notes.')
) AS v(category_slug, brand_name, name, slug, description)
JOIN categories c ON c.slug = v.category_slug
JOIN brands b ON b.name = v.brand_name;

CREATE TEMP TABLE seed_skus (
    product_slug text, sku_code text, display_name text, variant_signature text,
    price_paise bigint, stock integer, attributes jsonb
) ON COMMIT DROP;

INSERT INTO seed_skus VALUES
 ('flair-v2-gel-pen','FLR-V2-BLU-05','Blue 0.5 mm','ink_colour=blue;tip_size=0_5',1000,120,'{"ink_colour":"blue","tip_size":"0_5"}'),
 ('flair-v2-gel-pen','FLR-V2-BLK-05','Black 0.5 mm','ink_colour=black;tip_size=0_5',1000,90,'{"ink_colour":"black","tip_size":"0_5"}'),
 ('flair-v2-gel-pen','FLR-V2-RED-05','Red 0.5 mm','ink_colour=red;tip_size=0_5',1000,60,'{"ink_colour":"red","tip_size":"0_5"}'),
 ('flair-writo-meter-jumbo','FLR-WMJ-BLU-10','Blue 1.0 mm','ink_colour=blue;tip_size=1_0',2500,70,'{"ink_colour":"blue","tip_size":"1_0"}'),
 ('flair-writo-meter-jumbo','FLR-WMJ-BLK-10','Black 1.0 mm','ink_colour=black;tip_size=1_0',2500,65,'{"ink_colour":"black","tip_size":"1_0"}'),
 ('cello-butterflow-ball-pen','CEL-BTF-BLU-07','Blue 0.7 mm','ink_colour=blue;tip_size=0_7',1000,150,'{"ink_colour":"blue","tip_size":"0_7"}'),
 ('cello-butterflow-ball-pen','CEL-BTF-BLK-07','Black 0.7 mm','ink_colour=black;tip_size=0_7',1000,110,'{"ink_colour":"black","tip_size":"0_7"}'),
 ('cello-butterflow-ball-pen','CEL-BTF-RED-07','Red 0.7 mm','ink_colour=red;tip_size=0_7',1000,70,'{"ink_colour":"red","tip_size":"0_7"}'),
 ('pilot-v7-hi-tecpoint','PLT-V7-BLU-07','Blue 0.7 mm','ink_colour=blue;tip_size=0_7',7000,40,'{"ink_colour":"blue","tip_size":"0_7"}'),
 ('pilot-v7-hi-tecpoint','PLT-V7-BLK-07','Black 0.7 mm','ink_colour=black;tip_size=0_7',7000,35,'{"ink_colour":"black","tip_size":"0_7"}'),
 ('pilot-v7-hi-tecpoint','PLT-V7-RED-07','Red 0.7 mm','ink_colour=red;tip_size=0_7',7000,25,'{"ink_colour":"red","tip_size":"0_7"}'),
 ('parker-vector-fountain-pen','PRK-VCT-BLU-F','Blue Fine','body_colour=blue;nib_size=fine',55000,12,'{"body_colour":"blue","nib_size":"fine"}'),
 ('parker-vector-fountain-pen','PRK-VCT-BLK-F','Black Fine','body_colour=black;nib_size=fine',55000,15,'{"body_colour":"black","nib_size":"fine"}'),
 ('apsara-platinum-pencil','APS-PLT-HB-10','HB Pack of 10','lead_grade=hb;pack_size=10',8000,80,'{"lead_grade":"hb","pack_size":"10"}'),
 ('nataraj-621-pencil','NAT-621-HB-10','HB Pack of 10','lead_grade=hb;pack_size=10',6000,100,'{"lead_grade":"hb","pack_size":"10"}'),
 ('doms-zoom-ultimate-dark-pencil','DOM-ZUD-2B-10','2B Pack of 10','lead_grade=2b;pack_size=10',9000,75,'{"lead_grade":"2b","pack_size":"10"}'),
 ('camlin-grip-pro-mechanical-pencil','CAM-GPM-BLU-05','Blue 0.5 mm','body_colour=blue;lead_size=0_5',3000,45,'{"body_colour":"blue","lead_size":"0_5"}'),
 ('camlin-grip-pro-mechanical-pencil','CAM-GPM-BLK-05','Black 0.5 mm','body_colour=black;lead_size=0_5',3000,45,'{"body_colour":"black","lead_size":"0_5"}'),
 ('camlin-whiteboard-marker','CAM-WBM-BLU-10','Blue 1.0 mm','ink_colour=blue;tip_size=1_0',2500,55,'{"ink_colour":"blue","tip_size":"1_0"}'),
 ('camlin-whiteboard-marker','CAM-WBM-BLK-10','Black 1.0 mm','ink_colour=black;tip_size=1_0',2500,65,'{"ink_colour":"black","tip_size":"1_0"}'),
 ('camlin-whiteboard-marker','CAM-WBM-RED-10','Red 1.0 mm','ink_colour=red;tip_size=1_0',2500,45,'{"ink_colour":"red","tip_size":"1_0"}'),
 ('camlin-whiteboard-marker','CAM-WBM-GRN-10','Green 1.0 mm','ink_colour=green;tip_size=1_0',2500,35,'{"ink_colour":"green","tip_size":"1_0"}'),
 ('luxor-highlighter','LXR-HLT-GRN-1','Green Single','ink_colour=green;pack_size=1',3500,35,'{"ink_colour":"green","pack_size":"1"}'),
 ('faber-castell-textliner-48','FBC-T48-GRN-1','Green Single','ink_colour=green;pack_size=1',6000,30,'{"ink_colour":"green","pack_size":"1"}'),
 ('classmate-pulse-notebook','CLS-PLS-A5-SL-160','A5 Single Line 160 pages','paper_size=a5;ruling=single_line;page_count=160',7000,60,'{"paper_size":"a5","ruling":"single_line","page_count":"160"}'),
 ('classmate-pulse-notebook','CLS-PLS-A5-UR-160','A5 Unruled 160 pages','paper_size=a5;ruling=unruled;page_count=160',7000,40,'{"paper_size":"a5","ruling":"unruled","page_count":"160"}'),
 ('classmate-longbook','CLS-LNG-L-SL-200','Long Single Line 200 pages','paper_size=long;ruling=single_line;page_count=200',8500,70,'{"paper_size":"long","ruling":"single_line","page_count":"200"}'),
 ('classmate-longbook','CLS-LNG-L-SQ-200','Long Square Ruled 200 pages','paper_size=long;ruling=square;page_count=200',8500,30,'{"paper_size":"long","ruling":"square","page_count":"200"}'),
 ('camlin-premio-optipaper-notebook','CAM-PRM-A4-SL-160','A4 Single Line 160 pages','paper_size=a4;ruling=single_line;page_count=160',12000,35,'{"paper_size":"a4","ruling":"single_line","page_count":"160"}'),
 ('parker-quinkflow-refill','PRK-QFR-BLU-07','Blue 0.7 mm','ink_colour=blue;tip_size=0_7',12000,45,'{"ink_colour":"blue","tip_size":"0_7"}'),
 ('parker-quinkflow-refill','PRK-QFR-BLK-07','Black 0.7 mm','ink_colour=black;tip_size=0_7',12000,40,'{"ink_colour":"black","tip_size":"0_7"}'),
 ('camlin-fountain-pen-ink','CAM-FPI-BLU-50','Blue 50 ml','ink_colour=blue;capacity=50',5000,35,'{"ink_colour":"blue","capacity":"50"}'),
 ('camlin-fountain-pen-ink','CAM-FPI-BLK-50','Black 50 ml','ink_colour=black;capacity=50',5000,30,'{"ink_colour":"black","capacity":"50"}'),
 ('camlin-all-clear-eraser','CAM-ACE-5','Pack of 5','pack_size=5',1500,90,'{"pack_size":"5"}'),
 ('nataraj-dust-free-eraser','NAT-DFE-5','Pack of 5','pack_size=5',2500,80,'{"pack_size":"5"}'),
 ('apsara-long-point-sharpener','APS-LPS-BLU','Blue','body_colour=blue',1000,40,'{"body_colour":"blue"}'),
 ('apsara-long-point-sharpener','APS-LPS-RED','Red','body_colour=red',1000,40,'{"body_colour":"red"}'),
 ('camlin-sharpz-sharpener','CAM-SHZ-AST','Assorted','body_colour=assorted',1000,75,'{"body_colour":"assorted"}'),
 ('doms-colour-pencils','DOM-CP-12','12 colours','colour_count=12',8000,55,'{"colour_count":"12"}'),
 ('doms-colour-pencils','DOM-CP-24','24 colours','colour_count=24',16000,35,'{"colour_count":"24"}'),
 ('faber-castell-connector-pens','FBC-CON-12','12 colours','colour_count=12',15000,40,'{"colour_count":"12"}'),
 ('faber-castell-connector-pens','FBC-CON-24','24 colours','colour_count=24',28000,25,'{"colour_count":"24"}'),
 ('pidilite-fevistik-glue-stick','PID-FVS-5','5 ml','capacity=5',2500,60,'{"capacity":"5"}'),
 ('pidilite-fevistik-glue-stick','PID-FVS-15','15 ml','capacity=15',5000,45,'{"capacity":"15"}'),
 ('kangaro-hd-10d-stapler','KAN-HD10D-BLU','Blue','body_colour=blue',18000,20,'{"body_colour":"blue"}'),
 ('kangaro-hd-10d-stapler','KAN-HD10D-BLK','Black','body_colour=black',18000,25,'{"body_colour":"black"}'),
 ('post-it-notes-654','PST-654-AST','Assorted','body_colour=assorted',9500,30,'{"body_colour":"assorted"}');

INSERT INTO skus (product_id, sku_code, display_name, variant_signature)
SELECT p.id, s.sku_code, s.display_name, s.variant_signature
FROM seed_skus s JOIN products p ON p.slug = s.product_slug;

INSERT INTO sku_attribute_values (sku_id, attribute_definition_id, option_id)
SELECT sku.id, d.id, o.id
FROM seed_skus seed
JOIN skus sku ON sku.sku_code = seed.sku_code
CROSS JOIN LATERAL jsonb_each_text(seed.attributes) a(attribute_code, option_code)
JOIN attribute_definitions d ON d.code = a.attribute_code
JOIN attribute_options o ON o.attribute_definition_id = d.id AND o.code = a.option_code;

INSERT INTO sku_prices (sku_id, currency, amount_minor)
SELECT sku.id, 'INR', seed.price_paise
FROM seed_skus seed JOIN skus sku ON sku.sku_code = seed.sku_code;

INSERT INTO inventory_stock (sku_id, on_hand)
SELECT sku.id, seed.stock
FROM seed_skus seed JOIN skus sku ON sku.sku_code = seed.sku_code;

-- +goose Down
DELETE FROM inventory_stock WHERE sku_id IN (SELECT id FROM skus WHERE sku_code LIKE ANY (ARRAY['FLR-%','CEL-%','PLT-%','PRK-%','APS-%','NAT-%','DOM-%','CAM-%','LXR-%','FBC-%','CLS-%','PID-%','KAN-%','PST-%']));
DELETE FROM sku_prices WHERE sku_id IN (SELECT id FROM skus WHERE sku_code LIKE ANY (ARRAY['FLR-%','CEL-%','PLT-%','PRK-%','APS-%','NAT-%','DOM-%','CAM-%','LXR-%','FBC-%','CLS-%','PID-%','KAN-%','PST-%']));
DELETE FROM skus WHERE sku_code LIKE ANY (ARRAY['FLR-%','CEL-%','PLT-%','PRK-%','APS-%','NAT-%','DOM-%','CAM-%','LXR-%','FBC-%','CLS-%','PID-%','KAN-%','PST-%']);
DELETE FROM products WHERE slug IN ('flair-v2-gel-pen','flair-writo-meter-jumbo','cello-butterflow-ball-pen','pilot-v7-hi-tecpoint','parker-vector-fountain-pen','apsara-platinum-pencil','nataraj-621-pencil','doms-zoom-ultimate-dark-pencil','camlin-grip-pro-mechanical-pencil','camlin-whiteboard-marker','luxor-highlighter','faber-castell-textliner-48','classmate-pulse-notebook','classmate-longbook','camlin-premio-optipaper-notebook','parker-quinkflow-refill','camlin-fountain-pen-ink','camlin-all-clear-eraser','nataraj-dust-free-eraser','apsara-long-point-sharpener','camlin-sharpz-sharpener','doms-colour-pencils','faber-castell-connector-pens','pidilite-fevistik-glue-stick','kangaro-hd-10d-stapler','post-it-notes-654');
DELETE FROM category_attributes;
DELETE FROM attribute_options;
DELETE FROM attribute_definitions;
DELETE FROM categories;
DELETE FROM brands;
