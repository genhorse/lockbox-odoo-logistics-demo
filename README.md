# lb_logistics — External Multi-Vehicle Routing & LIFO Load Sheets for Odoo

A standalone Go microservice (`CGO_ENABLED=0`) that plugs into Odoo via PostgreSQL without modifying Odoo core modules. It distributes `stock_picking` delivery orders across your fleet using first-fit bin packing (weight & volume), fetches real road geometry from OSRM, renders an interactive route map with directional arrows, and generates printable A4 LIFO load sheets for warehouse staff.

Built as a public engineering demo by **Gennadiy Konev** (ex-Oracle Senior Application Developer) for Odoo studios, integrators, and logistics teams.

---

## Why an External Go Service?

Standard Odoo includes Inventory (`stock_picking`) and Fleet, but does not ship with multi-vehicle route planning, road-distance optimization, or proportional LIFO cargo layouts. Running heavy routing and bin-packing math in a small, static Go container next to Odoo keeps the ERP core clean, fast, and easy to upgrade.
* **Odoo version agnostic:** Reads only standard, long-standing PostgreSQL fields (`stock_picking.id`, `name`, `state`, `partner_id` and `res_partner.name`, `partner_latitude`, `partner_longitude`). Works out of the box across Odoo versions (pinned to `odoo:20.0` in this demo compose stack for reproducibility).

---

## Architecture

```text
Odoo PostgreSQL (stock_picking, res_partner)
        │
        ▼
lb_logistics (Go + First-Fit Bin Packing + Nearest-Neighbor) ──► OSRM (/route/v1/driving)
        │
        ├──► GET /                  (Interactive Leaflet map + directional arrows + vehicle switcher)
        ├──► GET /print?vehicle=... (Printable A4 LIFO Load Sheet with proportional SVG cargo bay)
        ├──► GET /api/v1/plan       (JSON API for multi-vehicle plan)
        └──► GET /health            (DB connectivity healthcheck)
```

---

## Quick Start in 5 Steps

### 1. Clone and configure `.env`
```bash
git clone https://github.com/genhorse/lockbox-odoo-logistics-demo.git
cd lockbox-odoo-logistics-demo
cp .env.example .env
```
Edit `.env` if your PostgreSQL host, user, password, or database name differs from the Odoo Docker defaults (`db` / `odoo` / `myodoo_secret` / `odoo`).

### 2. Start the stack with Docker Compose
```bash
docker compose up --build -d
```
This starts:
* **Odoo** on `http://localhost:8069`
* **PostgreSQL 16** (`db`)
* **lb_logistics** on `http://localhost:8096`

### 3. Initialize Odoo database, install apps, and seed coordinates (first run only)
Because `docker-compose.yml` starts PostgreSQL with only the system `postgres` database, the `odoo` database must be created through Odoo's web UI first:

1. Open `http://localhost:8069` in your browser.
2. Create a database named **`odoo`** (check the **`Demo data`** box so sample pickings and vehicles are loaded).
3. In **Apps**, activate **Inventory** and **Fleet**.
4. Seed demo partner coordinates for picking IDs `1, 25, 26, 27, 28`:
```bash
docker compose exec -T db psql -U odoo -d odoo < sql/demo_coordinates.sql
```
*(In production, coordinates come directly from Odoo's Geo-Localization module or your CRM import.)*

### 4. Open the map and A4 load sheet
* Interactive multi-vehicle map: `http://localhost:8096`
* JSON API: `http://localhost:8096/api/v1/plan`
* Health check: `http://localhost:8096/health`

With the default `logisticsd/fleet_specs.json` and sample cargo estimates (`415 kg` / `1.16 m³` total), orders automatically split across `1-ACK-205` (Nissan/Micra, `400 kg` / `1.0 m³` limit) and `1-AUD-001` (Volkswagen/Golf 8). Use the dropdown in the left sidebar to switch vehicles and click **Print Load Sheet (A4)** for the warehouse sheet.

### 5. Add a button inside Odoo (no custom module required)
To let dispatchers open the map straight from Odoo's menu bar:

1. Activate **Developer Mode** in Odoo (`Settings -> Activate the developer mode`).
2. Go to **Settings -> Technical -> User Interface -> Menu Items** and click **New**.
3. Fill in the menu item fields:
   * **Menu:** `LockBox Logistics`
   * **Parent Menu:** `Fleet` (or `Inventory`)
   * **Sequence:** `20`
   * **Action:** choose **`ir.actions.act_url`**, then click **Create and Edit...** (or create the action inline) with:
     * **Action Name:** `LockBox Logistics`
     * **Target Window:** `New Window` (`new`)
     * **Action URL:** `http://localhost:8096`
4. Save both records and refresh the page (`F5`) — **LockBox Logistics** will appear in the top menu bar.

---

## Configuration

* **`.env`** — PostgreSQL connection settings (`PG_HOST`, `PG_PORT`, `PG_USER`, `PG_PASSWORD`, `PG_DB`, `PG_SSLMODE`) and optional `OSRM_URL` (defaults to `[https://router.project-osrm.org](https://router.project-osrm.org)`; falls back to straight-line geometry if OSRM is unreachable).
* **`logisticsd/fleet_specs.json`** — External fleet and depot configuration (no hardcoded vehicle defaults in Go):
  * `depot`: name, address, `lat`, `lng`
  * `vehicles[]`: `license_plate`, `name`, `category`, `driver`, `max_weight_kg`, `max_volume_m3`, `length_cm`, `width_cm`, `height_cm`

---

## API Reference

| Endpoint | Method | Description |
| :--- | :--- | :--- |
| `/` | `GET` | Interactive Leaflet UI with vehicle dropdown, OSRM road route, yellow directional arrows, and LIFO cargo SVG. Accepts `?vehicle=<license_plate>`. |
| `/print` | `GET` | Printable A4 LIFO Load Sheet with proportional cargo bay diagram and checkbox table. Accepts `?vehicle=<license_plate>`. |
| `/api/v1/plan` | `GET` | Returns the full multi-vehicle plan (`routes[]`, `unassigned[]`, `vehicles[]`, `depot`, and top-level fields for the selected vehicle). |
| `/health` | `GET` | Returns `200 OK` when PostgreSQL responds to `Ping()`, otherwise `503 Service Unavailable`. |

---

## Current Demo Scope & Production Customization

This public demo intentionally keeps the setup minimal:
* Reads picking IDs `1, 25, 26, 27, 28` from PostgreSQL with sample cargo weights/volumes in `cargoEstimates` (`logisticsd/main.go`).
* Uses first-fit bin packing by weight and volume + nearest-neighbor stop ordering.

For client projects and Odoo studios, I customize and extend this into production (in **Go**, **Python**, or **C++**):
* Real product weights, volumes, and pallet counts directly from Odoo `stock.move` / `product.template`.
* Delivery time windows, driver breaks, temperature zones, and vehicle tags (e.g., `TAILGATE`).
* Rule engine for client-specific constraints and OTIF penalties.
* Two-way sync back to Odoo (`stock.picking` / Fleet) via JSON-RPC or REST API.
* Self-hosted OSRM instance for full offline/private routing without external API limits.

---

## Screenshots

### 1. Odoo Integration (Fleet Menu Button)
![Odoo Fleet with LockBox Logistics Menu](docs/odoo-fleet-menu.png)

### 2. Multi-Vehicle Route Map (OSRM + Directional Arrows)
![Multi-Vehicle Route Map](docs/map-vehicle-1.png)

### 3. Printable A4 LIFO Load Sheet
![Printable A4 LIFO Load Sheet](docs/lifo-print.png)

---

## Contact

Need a custom logistics or routing microservice for Odoo, or want to discuss licensing **LockBox Analytics**?

* **Email:** [gennadiy.konev@gmail.com](mailto:gennadiy.konev@gmail.com)
* **LinkedIn:** [linkedin.com/in/gennadiy-konev](https://www.linkedin.com/in/gennadiy-konev/)
* **Articles (Medium):** [medium.com/@gennadiy.konev](https://medium.com/@gennadiy.konev)
