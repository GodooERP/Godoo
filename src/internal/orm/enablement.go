package orm

import (
	"fmt"
	"sort"
)

// Persisted ir.module.module states (Odoo-shaped). Modules are never loaded
// dynamically: button actions only move a row to a pending state, and the
// next boot applies it.
const (
	ModuleUninstalled = "uninstalled" // available in the binary, not enabled
	ModuleToInstall   = "to install"  // enable requested, applied at next boot
	ModuleInstalled   = "installed"   // active in the registry loaded at boot
	ModuleToRemove    = "to remove"   // disable requested, applied at next boot
)

// Enablement is the outcome of resolving persisted module states at boot.
type Enablement struct {
	// Active lists the modules to compose into the registry, in dependency
	// order (dependencies before dependents).
	Active []string
	// Applied lists modules whose persisted state moved to "installed" during
	// this resolution (fresh rows, "to install" rows, auto-enabled deps).
	Applied []string
	// Removed lists modules whose "to remove" state was applied (now
	// "uninstalled").
	Removed []string
	// Unknown lists enabled rows naming modules that are not compiled into
	// this binary (e.g. a database shared across branches); their rows are
	// left untouched.
	Unknown []string
}

// ResolveEnablement reconciles the persisted ir.module.module records with
// the compiled-in module set (all) and returns the modules to load this boot.
//
// env must be backed by the base-only bootstrap registry (ir.module.module
// is defined there). Semantics:
//   - "installed" and "to install" rows are enabled; their transitive
//     dependencies are enabled too (rows written as "installed").
//   - modules with Module.AutoInstall and no row yet (fresh database or a
//     newly compiled auto-install addon) are enabled.
//   - base is always enabled.
//   - "to remove" rows drop out unless an enabled module requires them (then
//     they stay installed); applied removals become "uninstalled".
//   - every other discovered module gets (or keeps) an "uninstalled" row, so
//     the Apps list shows the full compiled-in catalogue.
func ResolveEnablement(env *Env, all map[string]*Module) (*Enablement, error) {
	if all["base"] == nil {
		return nil, fmt.Errorf("module %q is not available", "base")
	}
	if env.Reg.Models["ir.module.module"] == nil {
		return nil, fmt.Errorf("resolve enablement: model %q is not loaded", "ir.module.module")
	}

	rows := map[string]int{}
	states := map[string]string{}
	for _, id := range sortedRecordIDs(env.Store.All("ir.module.module")) {
		rec, _ := env.Store.Get("ir.module.module", id)
		name, _ := rec["name"].(string)
		if name == "" {
			continue
		}
		if _, dup := rows[name]; dup {
			continue // first row wins
		}
		rows[name] = id
		states[name], _ = rec["state"].(string)
	}

	names := make([]string, 0, len(all))
	for name := range all {
		names = append(names, name)
	}
	sort.Strings(names)

	requested := map[string]bool{"base": true}
	for _, name := range names {
		if states[name] == ModuleInstalled || states[name] == ModuleToInstall {
			requested[name] = true
			continue
		}
		if rows[name] == 0 && all[name].AutoInstall {
			requested[name] = true
		}
	}

	// Dependency-closure walk, dependencies first.
	active := make([]string, 0, len(names))
	seen := map[string]bool{}
	var visit func(name string) error
	visit = func(name string) error {
		if seen[name] {
			return nil
		}
		mod := all[name]
		if mod == nil {
			return fmt.Errorf("enabled module %q is not compiled into this build", name)
		}
		seen[name] = true
		deps := append([]string(nil), mod.Depends...)
		sort.Strings(deps)
		for _, dep := range deps {
			if err := visit(dep); err != nil {
				return err
			}
		}
		active = append(active, name)
		return nil
	}
	req := make([]string, 0, len(requested))
	for name := range requested {
		req = append(req, name)
	}
	sort.Strings(req)
	for _, name := range req {
		if err := visit(name); err != nil {
			return nil, err
		}
	}

	out := &Enablement{Active: active}
	activeSet := map[string]bool{}
	for _, name := range active {
		activeSet[name] = true
		id, hasRow := rows[name]
		switch {
		case !hasRow:
			if _, err := env.Create("ir.module.module", Attrs{
				"name": name, "state": ModuleInstalled,
			}); err != nil {
				return nil, fmt.Errorf("register module %s: %w", name, err)
			}
			out.Applied = append(out.Applied, name)
		case states[name] != ModuleInstalled:
			if err := env.Write("ir.module.module", []int{id}, Attrs{
				"state": ModuleInstalled,
			}); err != nil {
				return nil, fmt.Errorf("enable module %s: %w", name, err)
			}
			out.Applied = append(out.Applied, name)
		}
	}

	var removing []string
	for _, name := range names {
		if activeSet[name] {
			continue
		}
		_, hasRow := rows[name]
		if !hasRow {
			if _, err := env.Create("ir.module.module", Attrs{
				"name": name, "state": ModuleUninstalled,
			}); err != nil {
				return nil, fmt.Errorf("register module %s: %w", name, err)
			}
			continue
		}
		if states[name] == ModuleToRemove {
			removing = append(removing, name)
		}
	}
	if len(removing) > 0 {
		// Uninstall removes each module's external identifiers and the
		// records they own, like Odoo's uninstall data cleanup. Compose a
		// cleanup registry that also contains the modules being removed so
		// their records are unlinked through the ORM (delegate records and
		// recompute state included), not deleted as raw store rows.
		cleanupMods := append(append([]string(nil), active...), removing...)
		cleanupReg, err := LoadRegistry(all, cleanupMods)
		if err != nil {
			return nil, fmt.Errorf("load cleanup registry: %w", err)
		}
		cleanupEnv := NewEnvironmentWithStore(cleanupReg, env.Store)
		for _, name := range removing {
			if _, err := cleanupModuleXMLIDs(cleanupEnv, name); err != nil {
				return nil, err
			}
		}
		if err := cleanupEnv.Flush(); err != nil {
			return nil, fmt.Errorf("cleanup module data: %w", err)
		}
		for _, name := range removing {
			if err := env.Write("ir.module.module", []int{rows[name]}, Attrs{
				"state": ModuleUninstalled,
			}); err != nil {
				return nil, fmt.Errorf("disable module %s: %w", name, err)
			}
			out.Removed = append(out.Removed, name)
		}
	}

	for _, name := range sortedStringKeys(rows) {
		if _, ok := all[name]; ok {
			continue
		}
		switch states[name] {
		case ModuleInstalled, ModuleToInstall, ModuleToRemove:
			out.Unknown = append(out.Unknown, name)
		}
	}
	if err := env.Flush(); err != nil {
		return nil, fmt.Errorf("resolve enablement: %w", err)
	}
	return out, nil
}

func sortedRecordIDs(m map[int]Attrs) []int {
	ids := make([]int, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}

func sortedStringKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
