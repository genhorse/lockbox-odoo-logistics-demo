-- Sample coordinates around Louvain-la-Neuve (BE) for Odoo demo pickings (id IN 1, 25, 26, 27, 28).
-- Adjust partner IDs/coordinates if your Odoo demo database uses different IDs.

UPDATE res_partner SET partner_latitude = 50.6745, partner_longitude = 4.6210
WHERE id = (SELECT partner_id FROM stock_picking WHERE id = 1);

UPDATE res_partner SET partner_latitude = 50.6620, partner_longitude = 4.6020
WHERE id = (SELECT partner_id FROM stock_picking WHERE id = 25);

UPDATE res_partner SET partner_latitude = 50.6812, partner_longitude = 4.5985
WHERE id = (SELECT partner_id FROM stock_picking WHERE id = 26);

UPDATE res_partner SET partner_latitude = 50.6588, partner_longitude = 4.6340
WHERE id = (SELECT partner_id FROM stock_picking WHERE id = 27);

UPDATE res_partner SET partner_latitude = 50.6710, partner_longitude = 4.6480
WHERE id = (SELECT partner_id FROM stock_picking WHERE id = 28);
