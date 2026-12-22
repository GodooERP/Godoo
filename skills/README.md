# Agent Skills

Repository-hosted agent skills. Each subdirectory is one self-contained skill:

```
skills/<skill-name>/
├── SKILL.md          # required: YAML frontmatter (name, description, agent_created) + workflow
├── references/       # optional: loaded on demand for detailed reference material
├── scripts/          # optional: deterministic helper scripts
└── assets/           # optional: templates/boilerplate used in output
```

## Skills

| Skill | Purpose |
|---|---|
| [`odoo-addon-to-godoo`](odoo-addon-to-godoo/SKILL.md) | Convert an Odoo addon (Python models + XML views/data) into a compiled Godoo Go module and wire it into the server |

## Conventions

- Keep `SKILL.md` lightweight: activation signals, capability routing, hard
  constraints, and a verification gate. Detailed mappings and API notes live in
  `references/` and are loaded only when the task needs them.
- Point to live source (`src/internal/orm`, `src/addons/simple_task`) as the
  source of truth for evolving DSL APIs; do not copy API catalogues into skills.
- Validate a skill before committing:

```bash
python3 /Applications/WorkBuddy.app/Contents/Resources/app.asar.unpacked/resources/plugins/workbuddy-builtin/skills/skill-creator/scripts/quick_validate.py skills/<skill-name>
```

## Using these skills in WorkBuddy

Project-scoped skills are discovered from `.workbuddy/skills/`. To enable a
skill from this directory for local sessions, symlink it, e.g.:

```bash
mkdir -p .workbuddy/skills
ln -s ../../skills/odoo-addon-to-godoo .workbuddy/skills/odoo-addon-to-godoo
```
