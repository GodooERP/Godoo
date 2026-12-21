# Godoo

**A high-concurrency, statically typed Go backend for Odoo — with Odoo's
battle-tested OWL web client, QWeb, views and menus left intact.**

Godoo replaces Odoo's Python runtime and ORM with Go. It implements Odoo's
RPC contracts (`call_kw`, `call_button`, `get_views`, `load_menus`,
`action/load`, session lifecycle) so the stock Odoo Web Client runs against
it unchanged, while model logic is written as statically typed Go values
composed into a registry at boot.

Status: **working end-to-end MVP** — login, menus, CRUD with computed
fields/constraints/onchange, and the `simple_task` demo module in
list/kanban/calendar/pivot/graph views, all persisted in PostgreSQL.

## Principles

- **One database.** The Go server uses its own database (`godoo_backend`)
  exclusively — one database per server, created at boot if missing.
- **No dynamic features, no Python anywhere.** No `eval`/`exec` of Python
  strings — features that inherently need it (server-action code, stored
  domain/context expressions, cron code, QWeb evaluation) return an explicit
  error instead. Reboot to change the module set.
- **Modules are Go code.** Addons are compiled into the binary, discovered
  from `manifest.json` files at boot, and composed once by `LoadRegistry`.
- **Incremental.** Framework first (registry → engine → store → web
  plumbing), each phase verified with Go tests and browser/API checks.

## Features

| Area | State |
|---|---|
| ORM registry | `_inherit` extension, prototype mixins, partial field redefinition, `selection_add`, `Super()` method chains, `@depends` paths validated at load time, implicit audit fields |
| Engine | CRUD, defaults (incl. `DefaultFn`), sequences, ranked batched computes with cascade (`Flush`), `@api.constrains`, many2one/one2many/many2many (x2many commands 0–6), domain compiler, basic `onchange` |
| Storage | Generic JSONB rows in PostgreSQL behind an `orm.Store` interface (in-memory store for tests) |
| Web client | Sessions/login (pbkdf2, sid rotation, CSRF, password-fingerprint invalidation), `call_kw` + path-style variant, `call_button`, `get_views` with xpath inheritance, `load_menus`, `action/load` (act_window), translations/version endpoints |
| Sessions | **Redis-backed** (survive restarts), in-memory store for tests |
| Assets | Boot-time bundler: JS ESM → `odoo.define` transpiler, XML template registration, SCSS compiled with libsass; lazy bundles served via `/web/bundle/<name>` (calendar/graph/pivot) |
| Demo app | `simple_task` (tasks/projects/tags/categories/lines with computes), Users admin, My Preferences incl. Change Password wizard |

**Not yet:** ACL/record rules (any authenticated user currently has full
model access), PDF/reports, realtime bus, cron, binary attachments,
import/export, multi-database. Pivot/graph data endpoints
(`web_read_group`, `formatted_read_group`) are implemented; ACL arrives in a
later phase.

## Quick start

Prerequisites: **Go 1.27**, **PostgreSQL 16** on `127.0.0.1:5432`, **Redis**
(any recent version; Docker command below), **Docker** (for Redis).

```bash
go version        # go1.27.x
docker --version
psql --version    # PostgreSQL 16 client
```

### 1. PostgreSQL

```bash
# Start it if not already running (Homebrew on macOS/Linux):
brew services start postgresql@16

# One-time: create the godoo role (the server creates the
# godoo_backend database itself at boot)
psql -h 127.0.0.1 -U postgres -c "CREATE ROLE godoo LOGIN PASSWORD '123' CREATEDB;"
```

### 2. Redis (sessions)

```bash
# Create + start (first time). AOF persistence so sessions survive
# Redis restarts:
docker run -d --name godoo-redis --restart unless-stopped \
  -p 127.0.0.1:6379:6379 -v godoo-redis-data:/data \
  redis:7-alpine redis-server --appendonly yes

# Start / stop / restart an existing container later:
docker start godoo-redis
docker stop godoo-redis
docker restart godoo-redis

# Verify:
docker exec godoo-redis redis-cli ping    # PONG
```

If Redis is unreachable at boot the server fails fast with a clear error
rather than silently losing sessions.

### 3. Godoo

```bash
cd src

# Foreground (Ctrl+C to stop); first boot pre-generates asset
# bundles (~5-10 s):
go run ./cmd/server -c console.conf -d godoo_backend

# …or background with a log file:
nohup go run ./cmd/server -c console.conf -d godoo_backend \
  > /tmp/opencode/godoo-redis.log 2>&1 &

# …or compiled binary:
go build -o godoo ./cmd/server && ./godoo -c console.conf -d godoo_backend
```

Verify and open the client:

```bash
curl http://127.0.0.1:8070/health
# {"database":"godoo_backend","port":8070,"status":"ok"}
```

Open http://localhost:8070 — login `admin` / `admin`.

Stop a background instance:

```bash
kill $(ss -tlnp 2>/dev/null | grep ':8070' | sed -n 's/.*pid=\([0-9]*\).*/\1/p')
```

### Configuration

Odoo-style layering — **CLI > `console.conf` > defaults, no environment
variables** (`src/console.conf`):

| Key | Default | Meaning |
|---|---|---|
| `db_host` / `db_port` | `127.0.0.1` / `5432` | PostgreSQL |
| `db_user` / `db_password` | `godoo` / `123` (dev) | DB role |
| `http_port` | `8070` | HTTP listen port |
| `redis_host` / `redis_port` / `redis_password` | `127.0.0.1` / `6379` / — | Session store |
| `log_level` | `info` | `debug` shows per-request logs |

The `-d <dbname>` database is created at boot if missing (mirroring Odoo's
init), including schema init. A single database per server is supported.

## Architecture

```
Browser (stock OWL web client, QWeb views/menus)
   │  JSON-RPC: call_kw / call_button / get_views / load_menus / sessions
   ▼
cmd/server ── boot: config → DB ensure → schema → DiscoverModules → LoadRegistry
   │            → seed admin/metadata/demo → pre-generate asset bundles → HTTP
   ├── internal/webroutes   HTTP layer: login, sessions, RPC dispatch,
   │                        views/menus/actions, asset & bundle serving
   ├── internal/orm         Registry + engine (see below)
   ├── internal/store       PostgreSQL JSONB store (orm.Store impl)
   ├── internal/session     Session records: RedisStore (+ MemoryStore for tests)
   ├── internal/assets      JS/SCSS/XML bundler (libsass via reference venv)
   ├── internal/config      console.conf layering (CLI > file > defaults)
   └── internal/auth        pbkdf2 password hashing
        │
        ▼
PostgreSQL (godoo_records / godoo_counters / godoo_sequences)     Redis (sessions)
```

### ORM (`src/internal/orm`)

File layout follows the `orm-godoo` prototype:

| File | Contents |
|---|---|
| `registry.go` | `Module`/`ModelDef`/`FieldDef` types, `LoadRegistry` (toposort + composition), `Env`/`Call` dispatch with `InvokeSuper`, introspection (`Dump`, `MethodChain`, …) |
| `recompute.go` | `Create`/`Write`/`Unlink`, trigger marking, ranked `Flush` |
| `ranking.go` | Compute dependency ranks (cycles rejected at load) |
| `constraints.go` | `@api.constrains` queueing/execution |
| `sequences.go` | `DefaultFn`, `Clock`, store-backed `NextSeq` |
| `field_builder.go` / `model_builder.go` | Fluent DSL: `Define/Extend/Mixin/Fields…`, `Action/Transition/Before/After/Check`, field builders with per-record `Computed` |
| `record.go` | `Rec` single-record API (`Str/Num/Rel/Follow/Set…`), `Sum`, `CountIf` |
| `module_registry.go` | `Manifest`, `RegisterModule`, `DiscoverModules[FromRoots]` |
| `store.go` | `Store` interface + in-memory implementation |
| `domain.go`, `relational.go`, `convert.go` | Domain compiler, relational `FieldValue`s, numeric conversion helpers |

### Writing modules

An addon is a Go package with a `manifest.json` and an `init()` registering
its module factories; `main` discovers `./addons` (business modules) and
`./internal/addons` (framework modules) at boot:

```go
// addons/simple_task/simple_task.go (builder DSL style)
func Module() *orm.Module {
    return Addon("simple_task", []string{"base"},
        Define("simple.task.line").Fields(
            Ref("task_id", "simple.task").Required(),
            Number("qty").Default(1.0),
            Number("price_unit").Default(0.0),
            Monetary("subtotal").Computed(subtotal, "qty", "price_unit").
                Attrs("currency_field", "currency_id"),
        ),
    )
}

func subtotal(r Rec) any { return r.Num("qty") * r.Num("price_unit") }
```

```json
// addons/simple_task/manifest.json
{ "name": "simple_task", "depends": ["base"],
  "modules": ["simple_task"], "package": "godoo/addons/simple_task" }
```}

```go
// addons/simple_task/common.go
func init() { orm.RegisterModule("simple_task", Module) }
```

The verbose literal style (`&orm.Module{Models: []orm.ModelDef{{Name: …,
Fields: []orm.FieldDef{…}, Methods: map[string]orm.Method{…}}}}`) is equally
supported — the built-in `base` module uses it. Both produce the same
runtime metadata: partial field definitions merge across modules
(Odoo-style), method layers chain with `InvokeSuper`, and `@depends` paths
are validated when the registry loads, not at runtime.

### Storage design

Records are stored generically as JSONB
(`godoo_records(model, id, data)`, plus counter/sequence tables) behind the
`orm.Store` interface, instead of one SQL table per model. This keeps the
registry-driven schema trivially in sync with composed models, at the cost
of SQL-level querying — domains are currently compiled and evaluated in Go
(fetch-and-filter). Each `call_kw`/`call_button` runs in one PostgreSQL
transaction (commit on success, rollback on error).

## Project layout

```text
src/
├── cmd/server/            entry point (boot, discovery, HTTP server)
├── console.conf           dev configuration (PostgreSQL + Redis + port 8070)
├── addons/
│   └── simple_task/       demo business module (models, computes, XML views, demo data)
└── internal/
    ├── addons/
    │   ├── base/          framework module: res.users/company/currency, ir.* metadata models
    │   └── web/           copied Odoo web static assets (embedded, served + bundled)
    ├── orm/               registry + engine + builders (see table above)
    ├── store/             PostgreSQL JSONB store
    ├── session/           Redis + memory session stores
    ├── webroutes/         HTTP/RPC layer (login, call_kw, views, menus, actions, bundles)
    ├── assets/            bundle definitions + JS transpiler + SCSS compiler glue
    ├── auth/              pbkdf2 password hashing
    └── config/            Odoo-style configuration layering
```

## Development

```bash
cd src

# Day-to-day checks against a running server:
curl http://127.0.0.1:8070/health
tail -f /tmp/opencode/godoo-redis.log   # if started via nohup (see Quick start)

go vet ./...
go test ./...     # 67 tests; store/session integration tests use local PG + Redis
gofmt -w .
```

Server logs are request-aware (`method/path/status/bytes/duration` at DEBUG,
in `console.conf`'s `log_level = debug`): a failed RPC or a missing route
shows up there immediately — e.g. a 404 on `/web/dataset/call_button/…` was
how the form-button endpoint was found.

## Roadmap

- ACLs and record rules (`ir.model.access` / `ir.rule`)
- Full `res.partner` and the `sale` business module
- Batch relation loading (avoid N+1 in nested `web_read`)
- Binary attachments, import/export
- PDF reports, email/templates, realtime bus, cron workers
- Persistent regression harness: API contract tests against Godoo (:8070),
  plus headless-browser smoke tests

See `PLAN.md` for the phased status report and `TODO.md` for the task list;
`AGENTS.md` records the locked design constraints and verified dev
environment.

## License

GPL-3.0 — see [LICENSE](LICENSE). The web client assets under
`src/internal/addons/web/static/` are copied from Odoo 19.0 (LGPL).
