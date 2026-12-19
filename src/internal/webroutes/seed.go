package webroutes

import (
	"fmt"

	"godoo/internal/orm"
)

// SeedMetadata installs framework metadata records (module registry rows,
// a Users action/menu, res.users list/form views) on first boot. It is
// idempotent: existing records are never duplicated or reset.
func SeedMetadata(env *orm.Env, loadedModules []string) error {
	for _, name := range loadedModules {
		if ids := env.Store.Search("ir.module.module", "name", name); len(ids) == 0 {
			if _, err := env.Create("ir.module.module", orm.Attrs{
				"name": name, "state": "installed",
			}); err != nil {
				return fmt.Errorf("seed module %s: %w", name, err)
			}
		}
	}

	// Users action (act_window on res.users).
	actionID := 0
	if ids := env.Store.Search("ir.actions.act_window", "res_model", "res.users"); len(ids) > 0 {
		actionID = ids[0]
	} else {
		var err error
		actionID, err = env.Create("ir.actions.act_window", orm.Attrs{
			"name": "Users", "res_model": "res.users", "view_mode": "list,form",
		})
		if err != nil {
			return fmt.Errorf("seed users action: %w", err)
		}
	}

	// Settings app menu + Users child menu.
	if ids := env.Store.Search("ir.ui.menu", "name", "Settings"); len(ids) == 0 {
		appID, err := env.Create("ir.ui.menu", orm.Attrs{
			"name": "Settings", "sequence": 10,
		})
		if err != nil {
			return fmt.Errorf("seed settings menu: %w", err)
		}
		if _, err := env.Create("ir.ui.menu", orm.Attrs{
			"name": "Users", "parent_id": appID, "sequence": 10,
			"action": fmt.Sprintf("ir.actions.act_window,%d", actionID),
		}); err != nil {
			return fmt.Errorf("seed users menu: %w", err)
		}
	}

	// res.users list/form views.
	if ids := env.Store.Search("ir.ui.view", "model", "res.users"); len(ids) == 0 {
		views := []struct{ name, arch string }{
			{"res.users.list", `<list string="Users"><field name="login"/><field name="name"/><field name="active"/><field name="company_id"/></list>`},
			{"res.users.form", `<form string="User"><field name="login"/><field name="name"/><field name="lang"/><field name="company_id"/><field name="active"/></form>`},
		}
		for _, v := range views {
			if _, err := env.Create("ir.ui.view", orm.Attrs{
				"name": v.name, "model": "res.users", "arch_base": v.arch, "priority": 16,
			}); err != nil {
				return fmt.Errorf("seed view %s: %w", v.name, err)
			}
		}
	}
	return nil
}
