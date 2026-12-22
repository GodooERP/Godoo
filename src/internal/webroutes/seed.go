package webroutes

import (
	"encoding/json"
	"fmt"

	"godoo/internal/orm"
)

// ensureSeeded resolves a base metadata record by its external ID, falling
// back to the legacy natural-key lookup (databases seeded before
// ir.model.data existed) or creating it, then binds the xmlid to the row.
// When sync is true, fields present in vals are written where they differ so
// code-defined metadata converges on every boot; noupdate marks whether a
// later reload should preserve user edits (false for code-owned metadata).
func ensureSeeded(env *orm.Env, xmlid, model string, legacy func() int, vals orm.Attrs, noupdate, sync bool) (int, error) {
	module, name, ok := orm.SplitXMLID(xmlid)
	if !ok {
		return 0, fmt.Errorf("invalid xmlid %q", xmlid)
	}
	if row, ok := env.LookupXMLID(xmlid); ok && row.Model == model {
		if _, exists := env.Store.Get(row.Model, row.ResID); exists {
			if sync {
				if err := syncSeededValues(env, model, row.ResID, vals); err != nil {
					return 0, err
				}
			}
			if row.NoUpdate != noupdate {
				if err := env.SetXMLID(module, name, model, row.ResID, noupdate); err != nil {
					return 0, err
				}
			}
			return row.ResID, nil
		}
	}
	id := 0
	if legacy != nil {
		id = legacy()
	}
	if id != 0 {
		if sync {
			if err := syncSeededValues(env, model, id, vals); err != nil {
				return 0, err
			}
		}
	} else {
		var err error
		id, err = env.Create(model, vals)
		if err != nil {
			return 0, err
		}
	}
	if err := env.SetXMLID(module, name, model, id, noupdate); err != nil {
		return 0, err
	}
	return id, nil
}

// syncSeededValues writes only the fields of vals that differ from rec.
func syncSeededValues(env *orm.Env, model string, id int, vals orm.Attrs) error {
	rec, ok := env.Store.Get(model, id)
	if !ok {
		return fmt.Errorf("seed %s#%d: record disappeared", model, id)
	}
	diff := orm.Attrs{}
	for k, v := range vals {
		if !seededAttrEqual(rec[k], v) {
			diff[k] = v
		}
	}
	if len(diff) == 0 {
		return nil
	}
	return env.Write(model, []int{id}, diff)
}

// seededAttrEqual compares a stored attribute with a seed value; int/float
// representations are normalized because PostgreSQL JSONB returns numbers
// as float64 while code supplies ints.
func seededAttrEqual(a, b any) bool {
	if isNumericAttr(a) && isNumericAttr(b) {
		return orm.ToFloat(a) == orm.ToFloat(b)
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func isNumericAttr(v any) bool {
	switch v.(type) {
	case int, int32, int64, float32, float64, json.Number:
		return true
	}
	return false
}

// SeedMetadata installs framework base metadata records (Users/Apps actions
// and menus, system views) and binds their base.* external IDs on first
// boot. It is idempotent: existing records are reused (by external ID, or
// legacy natural key), never duplicated. Module rows in ir.module.module are
// managed by orm.ResolveEnablement, not here.
func SeedMetadata(env *orm.Env) error {
	// Users action (act_window on res.users).
	actionID, err := ensureSeeded(env, "base.action_res_users", "ir.actions.act_window",
		func() int {
			if ids := env.Store.Search("ir.actions.act_window", "res_model", "res.users"); len(ids) > 0 {
				return ids[0]
			}
			return 0
		},
		orm.Attrs{"name": "Users", "res_model": "res.users", "view_mode": "list,form"}, false, true)
	if err != nil {
		return fmt.Errorf("seed users action: %w", err)
	}

	// Apps action (act_window on ir.module.module): the on-demand enablement
	// list of every compiled-in addon.
	appsActionID, err := ensureSeeded(env, "base.action_ir_module_module", "ir.actions.act_window",
		func() int {
			if ids := env.Store.Search("ir.actions.act_window", "res_model", "ir.module.module"); len(ids) > 0 {
				return ids[0]
			}
			return 0
		},
		orm.Attrs{"name": "Apps", "res_model": "ir.module.module", "view_mode": "list,form"}, false, true)
	if err != nil {
		return fmt.Errorf("seed apps action: %w", err)
	}

	// Settings app menu + Users and Apps child menus. Legacy lookup matches
	// by name (and parent for child menus) so existing databases pick up
	// newer menus.
	settingsID, err := ensureSeeded(env, "base.menu_settings", "ir.ui.menu",
		func() int {
			if ids := env.Store.Search("ir.ui.menu", "name", "Settings"); len(ids) > 0 {
				return ids[0]
			}
			return 0
		},
		orm.Attrs{"name": "Settings", "sequence": 10}, false, true)
	if err != nil {
		return fmt.Errorf("seed settings menu: %w", err)
	}
	ensureMenu := func(xmlid, name string, sequence int, action string) error {
		_, err := ensureSeeded(env, xmlid, "ir.ui.menu",
			func() int {
				for _, id := range env.Store.Search("ir.ui.menu", "name", name) {
					rec, _ := env.Store.Get("ir.ui.menu", id)
					if parent, _ := orm.ToInt(rec["parent_id"]); parent == settingsID {
						return id
					}
				}
				return 0
			},
			orm.Attrs{
				"name": name, "parent_id": settingsID, "sequence": sequence,
				"action": action,
			}, false, true)
		if err != nil {
			return fmt.Errorf("seed %s menu: %w", name, err)
		}
		return nil
	}
	if err := ensureMenu("base.menu_users", "Users", 10, fmt.Sprintf("ir.actions.act_window,%d", actionID)); err != nil {
		return err
	}
	if err := ensureMenu("base.menu_apps", "Apps", 20, fmt.Sprintf("ir.actions.act_window,%d", appsActionID)); err != nil {
		return err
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
		xmlid    string
		name     string
		model    string
		arch     string
		priority int
	}{
		{"base.view_users_list", "res.users.list", "res.users", `<list string="Users"><field name="login"/><field name="name"/><field name="active"/><field name="company_id"/></list>`, 16},
		{"base.view_users_form", "res.users.form", "res.users", `<form string="User"><field name="login"/><field name="name"/><field name="lang"/><field name="company_id"/><field name="active"/></form>`, 16},
		{"base.view_users_preferences_form", "res.users.preferences.form", "res.users", prefsArch, 18},
		{"base.view_change_password_own_form", "change.password.own.form", "change.password.own", `<form string="Change Password"><group><field name="new_password" password="True" required="1"/><field name="confirm_password" password="True" required="1"/></group><footer><button name="change_password" type="object" string="Change Password" class="btn-primary" data-hotkey="q"/><button special="cancel" string="Cancel" class="btn-secondary" data-hotkey="x"/></footer></form>`, 16},
		{"base.view_module_list", "ir.module.module.list", "ir.module.module", `<list string="Apps" create="0" delete="0"><field name="name" readonly="1"/><field name="state" readonly="1"/><button name="button_install" type="object" string="Enable" class="btn-primary" invisible="state not in ('uninstalled', 'to remove')"/><button name="button_uninstall" type="object" string="Disable" class="btn-secondary" invisible="state not in ('installed', 'to install')"/></list>`, 16},
		{"base.view_module_form", "ir.module.module.form", "ir.module.module", `<form string="App" create="0" delete="0"><header><button name="button_install" type="object" string="Enable" class="btn-primary" invisible="state not in ('uninstalled', 'to remove')"/><button name="button_uninstall" type="object" string="Disable" class="btn-secondary" invisible="state not in ('installed', 'to install')"/></header><sheet><group><field name="name" readonly="1"/><field name="state" readonly="1"/><field name="latest_version" readonly="1"/></group></sheet></form>`, 16},
	}
	for _, v := range views {
		_, err := ensureSeeded(env, v.xmlid, "ir.ui.view",
			func() int {
				if ids := env.Store.Search("ir.ui.view", "name", v.name); len(ids) > 0 {
					return ids[0]
				}
				return 0
			},
			orm.Attrs{
				"name": v.name, "model": v.model,
				"arch_base": v.arch, "priority": v.priority,
			}, false, true)
		if err != nil {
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
