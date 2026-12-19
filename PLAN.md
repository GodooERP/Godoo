# Godoo — project report & plan

_Generated 2026-12-20 from the working session and verified against the
current tree (`TODO.md`, git log, live :8070 health). `Godoo.json` is the
earlier 2026-12-18 session export and is now stale (pre-dates the
`simple_task` module and several browser fixes); this file supersedes it._

## 1. Purpose

Godoo replaces Odoo's Python runtime and ORM with a **high-concurrency,
statically typed Go backend**, keeping Odoo's battle-tested presentation
layer (OWL web client, QWeb, views, menus) intact. It implements Odoo's
RPC contracts, view architecture, and session lifecycle in Go for
throughput and low memory overhead.

Standing constraints (see `AGENTS.md`):

- Single database only; the Go server never shares the Python reference DB.
- No dynamic features: no Python execution/eval anywhere. Modules are
  compiled into the binary and composed by `Load()` once at boot; reboot
  to change the module set.
- Business modules follow the former `go_sale/` prototype idiom:
  runtime-metadata `Module`/`ModelDef` values (partial `FieldDef`s,
  `Method` layers with `Super()`).
- Incremental development, each phase verified (Go tests + curl/headless
  browser) before moving on.
- Any feature that depends on the Python language in Odoo (server-action
  code, stored domain/context evaluation, cron code, QWeb evaluation)
  must be **discussed first**; the default is an explicit error, never
  eval/exec of Python strings.

## 2. Where we are

**Working end-to-end today:** the Go server on :8070 serves the login page,
OWL menus, and the seeded Users and Simple Tasks list/form views with
Odoo styling (compiled SCSS), and edits persist to PostgreSQL — verified
in headless Chromium and by curl. Login: `admin` / `admin`.

Environment (details in `AGENTS.md`): Go 1.27.5 (`src/go.mod`: go 1.27,
pgx v5.13.0), PostgreSQL 16 on 127.0.0.1:5432, Python reference
`odoo19_clean` (trimmed Odoo 19, port 8069, comparison only), Go server
DB `godoo_backend` (user `godoo`), created by the server at boot via
`-d godoo_backend` mirroring Odoo's init process.

| Area | State |
|---|---|
| Phase 0 — Prerequisites | ✅ Done (2/2) |
| Phase 1 — Server skeleton | ✅ Done (4/4): Odoo-style `console.conf` layering (CLI > file > defaults, no env vars), pgx pool, `/health`, graceful shutdown |
| Phase 2 — Registry/ORM core | ✅ Done (9/9): `Load()` toposort, `_inherit`/mixin composition, partial field redefinition, `Super()` chains, `@depends` load-time validation, implicit audit fields (`create_uid/write_uid/create_date/write_date`) |
| Phase 3 — Engine | ✅ Done (6/6): CRUD, defaults/`DefaultFn`, sequences, ranked batched compute `Flush` with cascade, `@api.constrains`, `UserError` |
| Phase 4 — PostgreSQL store | ✅ Done (5/5): generic JSONB storage (`godoo_records`, counters, sequences) behind `orm.Store`; in-memory store for tests; `BeginTx` commit/rollback used per `call_kw` |
| Phase 5 — Relational fields | ⚠️ Mostly implemented during Phase 6, checkboxes stale: domain compiler, x2many commands 0–6, relational reads (`FieldValue`), basic `onchange`. Remaining: batch loading without N+1, onchange hardening + tests |
| Phase 6 — Web plumbing/UI | ✅ 11/12: sessions/login (pbkdf2, in-memory sessions, CSRF incl. double-submit cookie surviving restarts), `call_kw` + path-style variant, `web_*` specification protocol, `get_views` (ancestor + descendant xpath composition, aggregated `models`), `load_menus`, `action/load` (act_window only; stored Python domain/context → explicit error), translations/version_info/image/service-worker endpoints, asset bundler (JS ESM→`odoo.define` transpiler, XML template registration, libsass-compiled CSS) served at `/web/assets/...`. Remaining: lazy graph/pivot bundles, deeper `session_info` |
| Business modules | `base` minimal (users/company/currency + metadata models). **`simple_task` done** (models/computes ported, XML views in `src/addons/simple_task/views/`, demo seed idempotent, browser-verified list/form/lines). `res.partner` (full) and `sale` not yet |
| Deferred post-MVP | ACL/`ir.rule`, advanced computed fields, templates/email, PDF, real-time bus, cron, binary attachments/import-export |

Browser bugs found and fixed via headless-Chromium console capture:
bootstrap `odoo is not defined`, transpiler `_t` bug aborting the bundle
at module 208/491 (loader rethrows factory errors), missing
`session.view_info`, `get_views` kwargs shape, path-style `call_kw`,
missing `avatar_*`/`write_date` fields, CSS SCSS compilation.

**Repo state:** branch `main` @ `9a203ad`, synced with origin
(3 commits: `init`, `add ignore`, `ignore Godoo.json session export`).
Working tree: only `AGENTS.md` modified-uncommitted (Go version + start
commands). `README.md` is an empty tracked file, `TODO.md` checkboxes
lag reality in Phases 5/6/8. The `go_sale/` prototype was removed before
the init commit and is not recoverable from git; `.gitignore` excludes
`odoo19_clean/`, `venv/`, and `Godoo.json`.

**Last verification:** full `go test ./...` pass (2026-12-19) and browser
flows (Users CRUD save, Simple Tasks list → form with Lines notebook and
subtotals) with no console errors.

## 3. Next steps

1. **Bookkeeping:** commit the `AGENTS.md` update; refresh stale
   `TODO.md` checkboxes (Phase 5 items done, Phase 8 `simple_task`,
   Phase 6 browser iteration); fill `README.md` with start commands
   (canonical commands live in `AGENTS.md`).
2. **Phase 7 gates:** add a minimal `res.partner` (needed by
   `res.users.partner_id` / `session_info`), then formalize the CRUD-loop
   acceptance (create/read/search/write/unlink on partner/users/tasks via
   OWL + rollback-on-error), and the relations/onchange integration gate.
3. **Phase 5 remainder:** batch relation loading for nested `web_read`
   (avoid N+1), proper `onchange` semantics + live-update tests; domain
   compiler SQL translation only if profiling demands it (currently
   fetch-and-filter in Go).
4. **Phase 6 remainder:** complete `session_info` nested fields
   (`user_settings`, `currencies`, …) against a captured Python-reference
   sample; decide pivot/graph — implement `web_read_group`/`read_group`
   or trim seeded `view_mode`s until implemented; lazy-bundle loading
   (graph/pivot) through the bundler.
5. **Phase 8 business modules:** finish `addons/base` (`res.partner`,
   `res.currency` completion, `mail.thread` mixin as needed), then `sale`
   — first decide whether to reconstruct the deleted `go_sale` sale spec
   from Odoo semantics or drop it from scope.
6. **Regression harness in-repo:** persist today's ad-hoc probes as a
   headless-browser smoke script and API contract checks against recorded
   Python-reference payloads, grown continuously (Phase 8 gate).

Deferred items stay gated: ACL/record rules, templates/PDF/bus/cron, and
every Python-dependent feature (full `action/load` evaluation, server
actions, cron code, QWeb evaluation) requires a prior discussion.
