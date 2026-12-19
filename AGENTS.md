Godoo replaces Odoo's Python runtime and ORM with a high-concurrency, statically typed Go backend while keeping Odoo's battle-tested presentation layer intact. By implementing Odoo's RPC contracts, view architecture, and session lifecycle in Go, Godoo delivers massive throughput and low memory overhead without sacrificing existing OWL components, QWeb reports/templates, or the standard Odoo Web Client experience.

1. it only support one database

2. dynamic features remove, can reboot server when need

3. go_sale/ is a reference prototype only (not real/production code) — final business modules keep its style: runtime-metadata Module/ModelDef values (partial FieldDefs, Method layers with Super()) composed by Load() once at boot

4. Go modules imports explains

5. view inherits and eval can be statically

6. develop incremently

7. High Concurrency & Low Memory Footprint

8. simple-task battle-tested

9. Environment (local dev, verified 2026-12-17; Go/start commands updated 2026-12-19):
   - Python reference: ./odoo19_clean is a trimmed Odoo 19.0 repo (addons: api_doc, base_import, base_setup, rpc, web + custom simple_task source in addons/, currently uninstalled in this DB; no sale/stock/product addons). Its venv is ./venv/odoo-core (Python 3.12.3).
   - Start Python reference (run from ./odoo19_clean, console.conf paths are relative): `../venv/odoo-core/bin/python ./odoo/odoo-bin -c console.conf -d odoo19_clean` — listens on port 8069. Database `odoo19_clean` on 127.0.0.1:5432, db user `odoo19` (password in console.conf); login `admin` / password `123`.
   - Go toolchain: `go1.27.5` installed (`go version`); `src/go.mod` declares `go 1.27`.
   - Godoo server: code lives in ./src, listens on port 8070. It must NOT share the database with odoo19_clean — it uses its own database `godoo_backend` as db user `godoo` / password `123` on 127.0.0.1:5432. Like Odoo, it reads console.conf (src/console.conf; CLI > file > defaults, no env vars) and creates the `-d` database at boot if missing. Login `admin` / `admin`.
   - Start Godoo (prerequisite: PostgreSQL listening on 127.0.0.1:5432; first boot pre-generates asset bundles, ~10s):
     - `cd /home/kiserp/workspace/Godoo/src && go run ./cmd/server -c console.conf -d godoo_backend`
     - Binary alternative (run from ./src so console.conf resolves): `go build -o godoo ./cmd/server && ./godoo -c console.conf -d godoo_backend`
   - PostgreSQL: 127.0.0.1:5432.
