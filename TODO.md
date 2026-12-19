# Godoo rewrite — task list

Goal: implement Odoo in Go (framework first), compared against the Python
reference in `./odoo19_clean`. Server code in `./src`, listens on port **8070**.
See `AGENTS.md` for project constraints and verified environment info.

Ordering principle: **framework-first** (registry → engine → store → web
plumbing), with browser/API verification gates from the incremental
development plan applied as exit criteria at the matching phases. Templates,
reports, real-time bus, and cron are **deferred post-MVP** (see bottom).

## Locked decisions

- [x] **Order:** framework first; business modules (e.g. `simple_task`, later
      `sale`) afterwards
- [x] **Database:** Go-native schema in a godoo-owned DB (PostgreSQL
      `127.0.0.1:5432`, db user `godoo` / password `123`) — must NOT share
      `odoo19_clean` (Python DB, user `odoo19`)
- [x] **Web client:** follow `odoo19_clean` structure — copy its web static
      assets into the Go codebase and serve them from Go
- [x] **Stack:** `pgx` PostgreSQL driver + current Go (installed: go1.27.4)
- [x] **Module style:** keep the `go_sale/` prototype idiom — runtime-metadata
      `Module`/`ModelDef` values (partial `FieldDef`s, `Method` layers with
      `Super()`), composed by `Load()` once at boot; reboot to change modules
      (no dynamic features). Modules are *compiled into the binary* and
      composed at boot. `go_sale/` itself is reference only, not imported.
- [x] **Deferred:** templates/reports/bus/cron (former Phase 5) are post-MVP,
      each an independent slice scheduled after business modules work

## Defaults (chosen, override anytime)

- [x] DB name: `godoo_backend` (owner `godoo`), created by the server at boot via `-d`
- [x] Go module path for `./src`: `godoo`, Go directive `1.27`
- [ ] Web static copied wholesale (49 MB / 2,178 files) to match the Python tree

## Phase 0 — Prerequisites

- [x] Pre-checks: `godoo_backend` absent before first boot; `odoo19_clean`
      baseline recorded (118 public tables after `simple_task` uninstall,
      verified unchanged after Go init)
- [x] DB creation is the server's job (mirroring Odoo): on `-d godoo_backend`
      startup the server creates the DB if missing — no manual `createdb`.
      Python reference on :8069 is comparison-only and is not tested.

## Phase 1 — Server skeleton (`src/`)

- [x] `src/go.mod` (module `godoo`, Go 1.27, dependency `jackc/pgx` v5)
- [x] `src/cmd/server/main.go`: Odoo-style config (CLI > `console.conf` >
      defaults, no env vars; `-c/-d/-p` etc.), pgx pool, graceful shutdown
- [x] `GET /health` endpoint; verified `go build`/`go vet`/`go test` and boot
      on :8070 with `-c console.conf -d godoo_backend` (curl + restart reuse)
- [x] Boot init mirrors Odoo: maintenance-DB check → `CREATE DATABASE`
      (UTF8, `template0`, `C` collate) if missing → reconnect → `pg_trgm`
      extension + `godoo_schema_version` marker. Registry-driven model
      tables arrive in Phase 2/4.

## Phase 2 — Registry / ORM core (`src/internal/orm`)

Port the `go_sale` prototype idiom with unit tests locking behavior:

- [x] Declarations: `Module{Name, Depends, Models}`, `ModelDef{Name, Inherit,
      Fields, Methods, Constrains}`, partial `FieldDef{Name, Type, Attrs}`
- [x] `Load()` + module toposort (cycle detection)
- [x] `_inherit` extension (same-name models) and prototype inheritance /
      mixin (`_name` + `_inherit`), fields + method chains copied underneath
- [x] Partial field redefinition (only attrs set are overridden),
      `selection_add` appends to `selection`
- [x] Method layer chains with `Call.Super()` dispatch order
- [x] `@api.depends` trigger tree built and validated at load time
      (bad paths fail at boot, not runtime); compute rank ordering
- [x] Field DSL helpers: `Char`, `Float`, `Integer`, `Datetime`,
      `Selection`, `Many2one`, `One2many`, `Computed(...)`
- [x] `Dump()` introspection of composed models
- [x] Tests: toposort/cycles, extension, mixin, redefinition, `selection_add`,
      `Super()` ordering, depends validation failure (cf. prototype
      `sale_broken` fixture)

## Phase 3 — Engine (`src/internal/orm`: `Env` CRUD/compute/constraints)

- [x] `Env` (registry + store + pending recomputes/constraints/sequences)
- [x] `Call` dispatch (`Env.Call(model, ids, method, args...)`, `call_kw` shape)
- [x] CRUD: `Create` (defaults incl. `DefaultFn`, sequences), `Read`, `Write`,
      `Unlink`, `Search` — over the in-memory store on `Env`
      (PostgreSQL-backed store arrives in Phase 4)
- [x] Compute engine: dependency-triggered recompute with batching/`Flush()`,
      one2many inverse propagation
- [x] Constraints: `@api.constrains` queued checks, `UserError`
- [x] Tests: compute propagation (`line_ids.subtotal` → `amount_total`),
      constraint failures, defaults/sequences

## Phase 4 — PostgreSQL store (`src/internal/store`)

- [x] Decide Go-native schema approach: **generic JSONB storage**
      (`godoo_records(model,id,data)`, `godoo_counters`, `godoo_sequences`)
      — rationale documented in `src/internal/store/store.go`
- [x] Implement store over pgx against the godoo-owned DB only
      (`PGStore` implements `orm.Store`; in-memory store keeps engine tests)
- [x] Boot-time schema init (create-if-absent); never touch `odoo19_clean`
- [x] Transaction support at store layer (`PGStore.BeginTx` commit/rollback);
      request layer (Phase 6) runs each `call_kw` in one tx
- [x] Tests: CRUD+compute round-trip against scratch DB `godoo_test_backend`
      (incl. reconnect persistence); tx rollback hides writes, commit persists

## Phase 5 — Relational fields (`src/internal/engine`)

Computed-field work beyond the basic depends/`Flush` engine (Phases 2–3,
already implemented) is **deferred** — see Deferred post-MVP.

ACLs/record rules are **deferred** (see Deferred post-MVP); authenticated
users currently have unrestricted model access except password hiding.

Pulled ahead of web plumbing so the engine is complete before the browser
acceptance gates:

- [ ] Batch relation loading (many2one display names, one2many/many2many
      resolution without N+1 queries)
- [ ] x2many commands (create/write/unlink/link semantics)
- [ ] Domain compiler (prefix operators, dotted paths) → SQL, injection-safe
- [ ] `onchange` RPC support (hooks during form edits)
- [ ] Tests: live onchange updates

## Phase 6 — Web plumbing, metadata & static (`src/internal/webroutes`)

Framework only — minimal system models needed for plumbing; full business
modules deferred to Phase 8.

- [x] Session handling + login (`admin`/`admin` seeded at boot, pbkdf2)
      against the godoo DB, `session_id` cookie (in-memory sessions,
      7-day sliding expiry, sid rotation, CSRF), `/web/session/authenticate`,
      `/web/session/destroy`, `/web/session/logout`, login page at `/web/login`
- [x] `/web/session/get_session_info` — match Odoo 19 shape (no `user_id` key;
      `uid`, `username`, `name`, `user_companies`, …)
- [x] `/web/dataset/call_kw` dispatch (`search`, `search_read`, `read`,
      `fields_get`, `name_get`, `name_search`, `create`/`write`/`unlink`,
      `load_menus`, `get_views`, basic `onchange`, `copy`, custom methods;
      x2many relational commands 0-6; each call runs in one PG transaction)
- [x] `get_views([(False, "list"|"form"|…)])` — tuple arg shape; combined arch
      from `ir.ui.view` (base + descendant xpath extensions in priority
      order, or explicit view's ancestor chain; generated fallback arch)
- [x] Minimal system models: `res.users`, `res.company`, `ir.ui.view`,
      `ir.ui.menu`, `ir.actions.act_window`, `ir.model`, `ir.module.module`
      — metadata seeded at boot (Users action/menu, res.users list/form)
- [x] Error envelope matching Odoo JSON-RPC error format (session endpoints)
- [x] Copy `odoo19_clean/odoo/addons/web/static` →
      `src/addons/web/static` (follow Python layout; 49 MB / 2,178 files)
- [x] Serve embedded via `go:embed` + `http.FS` (e.g. `/web/static/...`)
- [x] Asset bundler (`internal/assets`): bundle definitions transcribed from
      `web/__manifest__.py`, `include`/`remove`/`after`/glob resolution,
      JS ESM→`odoo.define` transpiler subset (incl. dynamic-import
      adaptation), XML template registration strings (OWL compiles in
      browser), CSS: all SCSS concatenated in bundle order and compiled
      with libsass (same library Odoo uses, via the reference venv worker;
      bootstrap-CSS fallback when unavailable). Served at
      `/web/assets/<bundle>.js|css`, pre-generated at boot
- [ ] Browser iteration on the real bundle (console errors from transpiler
      gaps / missing lazy bundles / session_info depth — needs a browser)

### Acceptance gates for Phase 6

- [x] **Gate (login handshake):** curl login flow + JSON-RPC returns a
      valid session payload (`session_id` cookie + `get_session_info`);
      browser OWL gate still pending with webclient bootstrap below
- [x] **Gate (metadata):** OWL Web Client loads navigation menus and opens
      seeded list and form views without console errors (verified in
      headless Chromium: Users list renders, record form opens and saves)

## Phase 7 — CRUD loop acceptance

- [ ] **Gate (CRUD loop):** full create/read/search/_read/write/unlink on
      `res.partner` via `call_kw` and in OWL list/form views persists in
      PostgreSQL; failed writes roll back cleanly
      (browser-verified edit/save round-trip on `res.users` form;
      `res.partner` model arrives in Phase 8)
- [ ] **Gate (relations/onchange):** integration tests pass for live
      onchange updates (ACL/`ir.rule` and computed-field hardening
      deferred, see below)

## Phase 8 — Business modules & regression suite

Business modules in the `go_sale` module idiom, incrementally (compiled into
the binary, composed at boot by `Load()`):

- [ ] `addons/base`: `res.partner` (full), `res.company`, `res.currency`,
      `mail.thread` mixin
- [ ] `addons/simple_task`: `simple.task/.line/.project/.tag/.category`
      (battle-tested reference; Python counterpart in
      `odoo19_clean/addons/simple_task`)
- [ ] `addons/sale`: `sale.order/.line` + `sale_stock` per the `go_sale`
      prototype spec (no Python sale addon exists in this repo)
- [ ] **Gate (regression):** automated API contract tests (replayed against
      Go :8070 vs Python :8069) and headless-browser regression suite pass;
      harness grown continuously from Phase 6, not built only here

## Deferred post-MVP (former Phase 5 — each an independent slice)

- [ ] HTML/email templates (`ir.template` / mail rendering in Go)
- [ ] Optional PDF service (wkhtmltopdf when present, else built-in fallback)
- [ ] Real-time bus (`/websocket` or long-polling notifications)
- [ ] PostgreSQL-locked cron workers (advisory locks so concurrent workers
      never double-execute; verify with concurrent workers)
- [ ] ACLs & record rules: `ir.model.access` checks and `ir.rule` row
      filtering (deferred 2026-12-17; until then any authenticated user can
      access any model)
- [ ] Computed fields (advanced): hooks beyond the basic depends/`Flush`
      engine from Phases 2–3 (deferred 2026-12-17)

## Later / explicitly out of the first pass

- [ ] Binary attachments (`/web/content`, `/web/image`), import/export,
      translations polish, multi-company polish
- [ ] Trim copied web static (tests/qunit subtrees) if size becomes a problem
