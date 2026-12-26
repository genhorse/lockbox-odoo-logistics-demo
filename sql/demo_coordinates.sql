-- Assign demo partners to stock pickings (works across fresh Odoo databases by matching partner name)
UPDATE stock_picking
SET partner_id = (SELECT id FROM res_partner WHERE name = 'Wood Corner' AND is_company = true LIMIT 1)
WHERE id = 1;

UPDATE stock_picking
SET partner_id = (SELECT id FROM res_partner WHERE name = 'Acme Corporation' AND is_company = true LIMIT 1)
WHERE id = 25;

UPDATE stock_picking
SET partner_id = (SELECT id FROM res_partner WHERE name = 'Gemini Furniture' AND is_company = true LIMIT 1)
WHERE id = 26;

UPDATE stock_picking
SET partner_id = (SELECT id FROM res_partner WHERE name = 'Ready Mat' AND is_company = true LIMIT 1)
WHERE id = 27;

UPDATE stock_picking
SET partner_id = (SELECT id FROM res_partner WHERE name = 'Azure Interior' AND is_company = true LIMIT 1)
WHERE id = 28;

-- Seed Louvain-la-Neuve demo coordinates for those partners
UPDATE res_partner SET partner_latitude = 50.6745, partner_longitude = 4.6210 WHERE name = 'Wood Corner' AND is_company = true;
UPDATE res_partner SET partner_latitude = 50.6880, partner_longitude = 4.6390 WHERE name = 'Acme Corporation' AND is_company = true;
UPDATE res_partner SET partner_latitude = 50.6580, partner_longitude = 4.6360 WHERE name = 'Gemini Furniture' AND is_company = true;
UPDATE res_partner SET partner_latitude = 50.6520, partner_longitude = 4.6020 WHERE name = 'Ready Mat' AND is_company = true;
UPDATE res_partner SET partner_latitude = 50.6650, partner_longitude = 4.6080 WHERE name = 'Azure Interior' AND is_company = true;
