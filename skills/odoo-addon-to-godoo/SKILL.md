---
name: odoo-addon-to-godoo
description: Convert an Odoo addon (Python models, XML views/actions/menus/data) into a Godoo Go module under src/addons/ and wire it into the server. Use when porting an Odoo module/addon to Godoo, migrating Odoo models or screens, creating a new statically typed Godoo business module from Odoo source, or when the request mentions Godoo 模块 / 把 Odoo addon 转成 Godoo / Odoo 模块移植 / Odoo 转 Godoo.
agent_created: true
---

# Odoo Addon → Godoo Module

Convert one Odoo addon at a time into a compiled Godoo module that preserves
the Odoo presentation layer (views, actions, menus, XML data) while replacing
the Python runtime/ORM with the Go `orm` DSL.

## Activation signals

Trigger this skill when the request mentions any of: converting/porting/migrating
an Odoo addon or module to Godoo, writing a Godoo business module, "Godoo 模块",
"把 Odoo addon 转成 Godoo", "Odoo 模块移植", or turning `models/*.py` +
`views/*.xml` into `src/addons/<name>/`.

## Non-negotiable constraints

1. **No Python runtime.** No embedding, shelling out to, or evaluating Python
   strings. Python-only behaviours (server actions, stored `domain`/`context`
   expressions, cron code, QWeb evaluation) must return an explicit error or be
   declared out of scope — never approximated with `eval`/reflection tricks.
2. **Compiled modules, single boot.** Modules are Go code composed once by
   `LoadRegistry`; reboot to change the installed set. No dynamic loading.
3. **One database.** Never touch the Python reference database (`odoo19_clean`).
4. **Read the live source before writing code.** This skill carries the process,
   not the API catalogue; the DSL and allowed field types evolve. Treat
   `src/internal/orm` (builders, registry, domain compiler) and the newest
   business modules under `src/addons/` (e.g. `uom`, `product`, and `crm` where
   present; `simple_task` is an earlier reference port) as the source of truth.
   When this document and the source disagree, follow the source and note the
   drift.
5. **Never fake unsupported features.** Surface them to the user with an
   explicit disposition (port now / explicit error / defer) before coding.

## Workflow

### 0. Survey the Odoo addon

Read `__manifest__.py`, `models/*.py`, `views/*.xml`, `data/*.xml`, `demo/*.xml`,
`security/*`, and the addon's statics. Produce a short inventory table:

- models: Python `_name`, `_inherit` (new model vs extension vs mixin), fields
  (type + key attrs), computes (`@api.depends`), constraints, public methods,
  `_order` / `_rec_name` if relied on by views;
- views: list/form/kanban/search/calendar/pivot/graph, inherits (`xpath`),
  actions (`act_window`), menus, client actions;
- data/demo records and `ref=`/`eval=` conventions;
- unsupported constructs (security/ACL, record rules, QWeb reports/templates,
  cron, `ir.cron`, binary attachment widgets, mail/activity mixins, bus, JS
  widgets/assets, workflow/onchange Python code, `fields.*` without a Godoo
  counterpart).

Decide `depends` against the modules actually installed: read the install list
in `src/cmd/server/main.go` and the manifests under `src/addons/` and
`src/internal/addons/`. `base` is the framework module; `simple_task` is a demo,
not a dependency. Ask the user only when scope or unsupported-behaviour
handling is genuinely ambiguous.

### 1. Map models to the Go DSL

Follow `references/conversion-mapping.md` for field types, computes,
constraints, method layers, `Super()`, and known portability gaps. Verify exact
constructor/method signatures in `src/internal/orm` before use.

Create `src/addons/<snake_name>/`:

- `<module>.go` — `Module()` returning `Addon(name, depends, Define(...),
  Extend(...), Mixin(...))`; computed helpers take `orm.Rec` and return a value;
  constraints via `.Check(fn, fields...)`; actions/state transitions via
  `.Action` / `.Transition` / `.Before` / `.After`; named RPC methods via
  `.Method(name, fn)` (or raw `ModelDef.Methods`); keep Odoo public method
  names (`action_confirm`, etc.) so RPC callers still resolve.
- `common.go` — local aliases for the DSL constructors used by the module plus
  `init() { orm.RegisterModule("<name>", Module) }`. Only alias what the module
  uses; check `internal/orm` for the current constructor names before aliasing.
- `manifest.json` — `name`, `depends` (installed Godoo modules only),
  `modules: ["<name>"]`, `package: "godoo/addons/<name>"`.

Keep model logic in typed Go; read values through `Rec.Str/Num/Int/Bool/Rel/
Follow` and write via `Rec.Set` or `Call` APIs — never assume JSONB round-trips
preserve Go numeric types.

### 2. Port views, actions, menus and data

- **Seed rule (non-negotiable).** Each module implements its own seed in
  exactly one file, `src/addons/<name>/seed.go`, exposing
  `Seed(env *orm.Env) error`. A module's seed writes only records owned by that
  module (its own models, views, actions, menu entries) and must not read,
  create or update another module's records. Never split seed definitions into
  additional module files (`ui.go`, `views.go`, `menus.go`, …) and never mix
  two modules' seed into one file. Generic helpers (e.g. `internal/seed`) may
  be reused, but they carry no module data and none is another module's seed.
- **XML data loading (Odoo parity).** Port Odoo data as XML files under
  `views/*.xml` and `data/*.xml` (same `<record>` / `<menuitem>` / `ref` /
  restricted `eval` shape as Odoo), embedded with `go:embed` in `seed.go` and
  loaded by calling a generic XML loader — never hand-write views, actions,
  menus or business rows as Go literal tables. `seed.go` keeps only embedded
  paths, the loader call and small lookup helpers.
- **Locate the loader from the current branch.** Check `src/internal/seed`
  first: if it exists, call its `XML(env, content)` in load order (data files,
  then views). If the branch has no shared loader yet, use the XML subset
  implemented in `src/addons/simple_task/views.go` as the legacy reference, or
  port/extract a loader before inventing a new format — do not silently revert
  to Go literals. Record whichever choice was made.
- Seed must be idempotent across reboots (natural-key lookup / xmlid reuse).
  Verify two consecutive `Seed` calls do not duplicate records, and that
  running one module's `Seed` alone creates no records owned by another module.
- Views referencing fields that do not exist yet fail at seed/spec time; either
  port the field (even as a deferred stub, as `simple_task` does for binaries)
  or trim the view and record the gap.

### 3. Wire the module into the server

1. Import the addon package for its `init` registration in `src/cmd/server/main.go`.
2. Append the module name to the `LoadRegistry(..., []string{...})` install list,
   in dependency order.
3. Call its `Seed(env)` after the base admin/metadata seeds, in the same order
   as the install list.
4. Confirm no duplicate module name across `./addons` and `./internal/addons`
   (discovery treats duplicates as an error).

### 4. Verify before reporting

Run and report concrete evidence (commands + results):

- `go build ./...` and `go test ./...` from `src/`; add a module test modeled
  on the newest module tests (`src/addons/uom/uom_test.go`,
  `src/addons/product/product_test.go`, `src/addons/crm/crm_test.go` where
  present) covering computes, defaults, constraints, relations, and seed
  idempotency/ownership against `orm.NewEnvironment`.
- Expect a pre-existing baseline failure on some branches
  (`internal/orm TestDisplayNameFallbacksAndFieldValue` on `main`, fixed in
  `feature/ci`). If the only failure is that known baseline, mark it as
  pre-existing rather than a regression; if anything else fails, fix it.
- Confirm the registry loads the module and its models appear in
  `env.Reg.Models`; confirm view/model field references match.
- If an Odoo reference checkout and PostgreSQL are available, start the server
  and exercise login + the new menu/views (Web RPC smoke test where feasible);
  otherwise state clearly what was not run.
- Report what was ported, what was stubbed, and what was intentionally left
  unsupported with the reason.

### Stop and ask when

- The addon depends on ACL/record rules or another absent framework capability
  and the user expects real enforcement.
- A Python compute/method needs Python semantics that cannot be expressed as
  typed Go without redesigning the behaviour.
- The port would change existing public RPC contracts or database contents.
- Scope is multi-addon and the dependency/porting order is unclear.

## References

- `references/conversion-mapping.md` — Odoo → Godoo semantic mapping, seed
  ownership rules, and known gaps. Load before writing model or seed code.
