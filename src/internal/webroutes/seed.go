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

	// System views, upserted by name: databases created before a view
	// existed (or before its arch changed) pick up the current arch on
	// next boot. The preferences arch mirrors Python's
	// view_users_form_simple_modif (header, Preferences/Calendar/
	// Security notebook pages, Update Preferences footer), limited to
	// fields and buttons Godoo implements: the API-keys and devices
	// sections of Python's Security page are omitted (their models do
	// not exist yet), as is the "add a language" action button.
	prefsArch := `<form string="My Preferences" edit="1"><sheet>` +
		`<widget name="notification_alert"/>` +
		`<div class="d-flex align-items-center"><div>` +
		`<field name="image_1920" widget="contact_image" options="{'preview_image': 'avatar_128'}"/>` +
		`<field name="avatar_128" invisible="1"/>` +
		`</div><div class="oe_title flex-fill ms-2">` +
		`<h1 class="d-flex align-items-center"><field name="name"/></h1>` +
		`<h5 class="d-flex align-items-baseline mb-0"><i class="fa fa-fw fa-envelope text-primary" title="Email"/><field name="email" placeholder="Email" class="w-75"/></h5>` +
		`<h5 class="d-flex align-items-baseline mb-0"><i class="fa fa-fw fa-phone text-primary" title="Phone"/><field name="phone" placeholder="Phone" class="w-75"/></h5>` +
		`</div></div>` +
		`<notebook>` +
		`<page string="Preferences" name="preferences_page"><group><group>` +
		`<label for="lang"/><field name="lang" required="1"/>` +
		`<field name="signature"/>` +
		`</group><group name="other_preferences"/></group></page>` +
		`<page name="calendar" string="Calendar"><group><group name="calendar_preferences">` +
		`<field name="tz" widget="timezone_mismatch" options="{'tz_offset_field': 'tz_offset'}"/>` +
		`<field name="tz_offset" invisible="1"/>` +
		`</group><group name="other_calendar_preferences"/></group></page>` +
		`<page string="Security" name="page_security">` +
		`<div name="auth" class="d-flex"><div class="col-7 col-sm-6 col-lg-3 d-flex flex-column"><span class="o_form_label">Change Password</span><span class="text-muted">Update if compromised.</span></div>` +
		`<button name="preference_change_password" type="object" string="Change password" class="btn btn-secondary h-100 my-auto"/></div>` +
		`</page></notebook>` +
		`<footer><button name="preference_save" type="object" string="Update Preferences" class="btn-primary" data-hotkey="q"/>` +
		`<button name="preference_cancel" string="Discard" special="cancel" data-hotkey="x" class="btn-secondary"/></footer>` +
		`</sheet></form>`
	views := []struct {
		name     string
		model    string
		arch     string
		priority int
	}{
		{"res.users.list", "res.users", `<list string="Users"><field name="login"/><field name="name"/><field name="active"/><field name="company_id"/></list>`, 16},
		{"res.users.form", "res.users", `<form string="User"><field name="login"/><field name="name"/><field name="lang"/><field name="company_id"/><field name="active"/></form>`, 16},
		{"res.users.preferences.form", "res.users", prefsArch, 18},
		{"change.password.own.form", "change.password.own", `<form string="Change Password"><group><field name="new_password" password="True" required="1"/><field name="confirm_password" password="True" required="1"/></group><footer><button name="change_password" type="object" string="Change Password" class="btn-primary" data-hotkey="q"/><button special="cancel" string="Cancel" class="btn-secondary" data-hotkey="x"/></footer></form>`, 16},
	}
	for _, v := range views {
		if ids := env.Store.Search("ir.ui.view", "name", v.name); len(ids) > 0 {
			rec, _ := env.Store.Get("ir.ui.view", ids[0])
			if rec["arch_base"] != v.arch {
				if err := env.Write("ir.ui.view", []int{ids[0]}, orm.Attrs{
					"arch_base": v.arch, "priority": v.priority, "model": v.model,
				}); err != nil {
					return fmt.Errorf("seed view %s: %w", v.name, err)
				}
			}
			continue
		}
		if _, err := env.Create("ir.ui.view", orm.Attrs{
			"name": v.name, "model": v.model, "arch_base": v.arch, "priority": v.priority,
		}); err != nil {
			return fmt.Errorf("seed view %s: %w", v.name, err)
		}
	}

	// Backfill computed tz_offset on users created before the field
	// existed (rewriting tz queues the recompute).
	for _, id := range env.AllIDs("res.users") {
		if v := env.Read("res.users", id, "tz_offset"); v == nil || v == false {
			if err := env.Write("res.users", []int{id}, orm.Attrs{
				"tz": env.Read("res.users", id, "tz"),
			}); err != nil {
				return fmt.Errorf("backfill tz_offset for user %d: %w", id, err)
			}
		}
	}
	if err := env.Flush(); err != nil {
		return fmt.Errorf("backfill tz_offset: %w", err)
	}
	return nil
}
