// Package base is the framework's minimal system module, written in the
// go_sale idiom. It defines only the models the web layer needs to boot
// (users/companies); full base features arrive with business modules.
package base

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"godoo/internal/auth"
	"godoo/internal/orm"
)

// init makes the base module available to manifest-based addon
// discovery (orm.DiscoverModules in cmd/server).
func init() {
	orm.RegisterModule("base", Module)
}

// Module returns the base framework module.
func Module() *orm.Module {
	models := []orm.ModelDef{
		{
			Name: "res.currency",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "symbol", Type: "char"},
				{Name: "active", Type: "boolean", Attrs: orm.Attrs{"default": true}},
			},
		},
		{
			Name: "ir.model",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char"},
				{Name: "model", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "state", Type: "char", Attrs: orm.Attrs{"default": "manual"}},
			},
		},
		{
			// External identifiers (Odoo ir.model.data): the stable
			// "module.name" handle for a record owned by a module, used by
			// seeds, ref= / env.Ref resolution and uninstall cleanup.
			Name: "ir.model.data",
			Fields: []orm.FieldDef{
				{Name: "module", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "name", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "model", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "res_id", Type: "integer"},
				{Name: "complete_name", Type: "char"},
				{Name: "noupdate", Type: "boolean", Attrs: orm.Attrs{"default": false}},
			},
			Methods: map[string]orm.Method{
				"_check_unique": checkXMLIDUnique,
			},
			Constrains: []orm.Constraint{
				{Fields: []string{"module", "name"}, Method: "_check_unique"},
			},
		},
		{
			Name: "ir.module.module",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "state", Type: "char", Attrs: orm.Attrs{"default": "uninstalled"}},
				{Name: "latest_version", Type: "char"},
			},
			Methods: map[string]orm.Method{
				"button_install":   moduleButtonInstall,
				"button_uninstall": moduleButtonUninstall,
			},
		},
		{
			Name: "ir.ui.view",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char"},
				{Name: "model", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "priority", Type: "integer", Attrs: orm.Attrs{"default": 16}},
				{Name: "arch_base", Type: "text"},
				{Name: "inherit_id", Type: "many2one", Attrs: orm.Attrs{"comodel": "ir.ui.view"}},
				{Name: "active", Type: "boolean", Attrs: orm.Attrs{"default": true}},
			},
		},
		{
			Name: "ir.actions.act_window",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char"},
				{Name: "res_model", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "view_mode", Type: "char", Attrs: orm.Attrs{"default": "list,form"}},
				{Name: "domain", Type: "char"},
				{Name: "context", Type: "char"},
				{Name: "target", Type: "char"},
				{Name: "help", Type: "text"},
				{Name: "path", Type: "char"},
			},
		},
		{
			Name: "ir.ui.menu",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "parent_id", Type: "many2one", Attrs: orm.Attrs{"comodel": "ir.ui.menu"}},
				{Name: "action", Type: "char"},
				{Name: "sequence", Type: "integer", Attrs: orm.Attrs{"default": 10}},
				{Name: "web_icon", Type: "char"},
			},
		},

		{
			// Abstract image mixin (Odoo avatar.mixin). Values are stored as
			// provided (base64); image resizing / derived avatars belong to
			// the binary pipeline and are deferred, so the avatar_* fields
			// share image_1920's contract for now.
			Name: "avatar.mixin",
			Fields: []orm.FieldDef{
				{Name: "image_1920", Type: "image"},
				{Name: "avatar_128", Type: "image"},
				{Name: "avatar_256", Type: "image"},
				{Name: "avatar_512", Type: "image"},
				{Name: "avatar_1024", Type: "image"},
			},
		},
		{
			Name: "res.partner.category",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "active", Type: "boolean", Attrs: orm.Attrs{"default": true}},
				{Name: "color", Type: "integer", Attrs: orm.Attrs{"default": 0}},
			},
		},
		{
			Name:    "res.partner",
			Inherit: []string{"avatar.mixin"},
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char", Attrs: orm.Attrs{"required": true, "string": "Name"}},
				{Name: "display_name", Type: "char", Attrs: orm.Computed("_compute_display_name", "name", "email")},
				{Name: "active", Type: "boolean", Attrs: orm.Attrs{"default": true}},
				{
					Name: "type", Type: "selection", Attrs: orm.Attrs{
						"default": "contact",
						"selection": []any{
							[]any{"contact", "Contact"},
							[]any{"invoice", "Invoice Address"},
							[]any{"delivery", "Delivery Address"},
							[]any{"other", "Other Address"},
						},
					},
				},
				{
					Name: "company_type", Type: "selection", Attrs: orm.Attrs{
						"default": "person",
						"selection": []any{
							[]any{"person", "Individual"},
							[]any{"company", "Company"},
						},
					},
				},
				{Name: "is_company", Type: "boolean", Attrs: orm.Computed("_compute_is_company", "company_type")},
				{Name: "email", Type: "char"},
				{Name: "phone", Type: "char"},
				{Name: "mobile", Type: "char"},
				{Name: "street", Type: "char"},
				{Name: "street2", Type: "char"},
				{Name: "city", Type: "char"},
				{Name: "zip", Type: "char"},
				{Name: "function", Type: "char", Attrs: orm.Attrs{"string": "Job Position"}},
				{Name: "vat", Type: "char"},
				{Name: "website", Type: "char"},
				{Name: "ref", Type: "char"},
				{Name: "comment", Type: "text"},
				{Name: "signature", Type: "text"},
				{Name: "parent_id", Type: "many2one", Attrs: orm.Attrs{"comodel": "res.partner", "string": "Related Company"}},
				{
					Name: "child_ids", Type: "one2many",
					Attrs: orm.Attrs{"comodel": "res.partner", "inverse": "parent_id", "string": "Contact"},
				},
				{
					Name: "commercial_partner_id", Type: "many2one",
					Attrs: orm.With(
						orm.Computed("_compute_commercial_partner_id", "parent_id", "is_company", "parent_id.is_company"),
						"comodel", "res.partner", "string", "Commercial Entity"),
				},
				{Name: "company_id", Type: "many2one", Attrs: orm.Attrs{"comodel": "res.company"}},
				{
					Name: "category_id", Type: "many2many",
					Attrs: orm.Attrs{"comodel": "res.partner.category", "string": "Tags"},
				},
				{
					Name: "user_ids", Type: "one2many",
					Attrs: orm.Attrs{"comodel": "res.users", "inverse": "partner_id"},
				},
			},
			Methods: map[string]orm.Method{
				"_compute_is_company":            computeIsCompany,
				"_compute_commercial_partner_id": computeCommercialPartnerID,
				"_compute_display_name":          computePartnerDisplayName,
			},
		},

		{
			// res.company _inherits res.partner via partner_id: company
			// identity/contact fields (name, email, address, ...) live on
			// the partner record and are exposed as delegated proxy fields.
			// Declared after res.partner: LoadRegistry installs `_inherits`
			// as each definition is applied, so the delegate target must
			// already exist.
			Name:      "res.company",
			Delegates: map[string]string{"res.partner": "partner_id"},
			Fields: []orm.FieldDef{
				{
					Name: "partner_id", Type: "many2one",
					Attrs: orm.Attrs{
						"comodel": "res.partner", "required": true,
						"ondelete": "cascade", "string": "Partner",
					},
				},
			},
		},
		{
			// res.users _inherits res.partner via partner_id: contact
			// fields (name, email, phone, signature, images) live on the
			// partner record and are exposed as delegated proxy fields;
			// only authentication/preference fields stay local.
			Name:      "res.users",
			Delegates: map[string]string{"res.partner": "partner_id"},
			Fields: []orm.FieldDef{
				{Name: "login", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "password", Type: "char"},
				{
					Name: "partner_id", Type: "many2one",
					Attrs: orm.Attrs{
						"comodel": "res.partner", "required": true,
						"ondelete": "cascade", "string": "Related Partner",
					},
				},
				{Name: "lang", Type: "char", Attrs: orm.Attrs{"default": "en_US"}},
				{Name: "active", Type: "boolean", Attrs: orm.Attrs{"default": true}},
				{Name: "company_id", Type: "many2one", Attrs: orm.Attrs{"comodel": "res.company"}},
				{Name: "tz", Type: "char", Attrs: orm.Attrs{"default": "UTC"}},
				{Name: "tz_offset", Type: "char", Attrs: orm.Computed("_compute_tz_offset", "tz")},
			},
			Methods: map[string]orm.Method{
				"action_get":                 actionGet,
				"preference_save":            preferenceSave,
				"preference_change_password": preferenceChangePassword,
				"_compute_tz_offset":         computeTZOffset,
			},
		},
		{
			// Transient wizard behind Preferences -> Change password
			// (Python change.password.own).
			Name: "change.password.own",
			Fields: []orm.FieldDef{
				{Name: "new_password", Type: "char", Attrs: orm.Attrs{"string": "New Password"}},
				{Name: "confirm_password", Type: "char", Attrs: orm.Attrs{"string": "New Password (Confirmation)"}},
			},
			Methods: map[string]orm.Method{
				"change_password":              changePassword,
				"_check_password_confirmation": checkPasswordConfirmation,
			},
			Constrains: []orm.Constraint{
				{Fields: []string{"new_password", "confirm_password"}, Method: "_check_password_confirmation"},
			},
		},
	}
	return &orm.Module{Name: "base", Models: models}
}

// checkXMLIDUnique is the (module, name) unique constraint on
// ir.model.data: one external identifier can only point at one row.
func checkXMLIDUnique(c *orm.Call, _ ...any) (any, error) {
	for _, id := range c.IDs {
		rec, ok := c.Env.Store.Get("ir.model.data", id)
		if !ok {
			continue
		}
		module, _ := rec["module"].(string)
		name, _ := rec["name"].(string)
		for _, other := range c.Env.Store.Search("ir.model.data", "module", module) {
			if other == id {
				continue
			}
			orec, ok := c.Env.Store.Get("ir.model.data", other)
			if !ok || orec["name"] != name {
				continue
			}
			return nil, orm.NewUserError("The external ID %q is already assigned.", module+"."+name)
		}
	}
	return nil, nil
}

// actionGet implements res.users.action_get (Python:
// env.ref('base.action_res_users_my').read()[0]): the act_window the web
// client's "My Preferences" menu item opens, bound to the seeded
// preferences form view. The caller sets res_id to the current user.
func actionGet(c *orm.Call, _ ...any) (any, error) {
	action := map[string]any{
		"type":      "ir.actions.act_window",
		"name":      "Change My Preferences",
		"res_model": "res.users",
		"view_mode": "form",
		"target":    "new",
	}
	for _, id := range c.Env.Store.Search("ir.ui.view", "model", "res.users") {
		if rec, ok := c.Env.Store.Get("ir.ui.view", id); ok && rec["name"] == "res.users.preferences.form" {
			action["views"] = []any{[]any{id, "form"}}
			break
		}
	}
	return action, nil
}

// computeTZOffset implements _compute_tz_offset: the current UTC offset
// of the user's timezone formatted like Python's %z (e.g. "+0100").
func computeTZOffset(c *orm.Call, _ ...any) (any, error) {
	out := map[int]any{}
	for _, id := range c.IDs {
		tz, _ := c.Env.Read("res.users", id, "tz").(string)
		loc := time.UTC
		if tz != "" {
			if loaded, err := time.LoadLocation(tz); err == nil {
				loc = loaded
			}
		}
		_, off := time.Now().In(loc).Zone()
		sign := byte('+')
		if off < 0 {
			sign = '-'
			off = -off
		}
		out[id] = fmt.Sprintf("%c%02d%02d", sign, off/3600, (off%3600)/60)
	}
	return out, nil
}

// preferenceSave implements the preferences form's Update Preferences
// button: the form record is already saved by the client, so like
// Python it just asks the web client to reload its context.
func preferenceSave(c *orm.Call, _ ...any) (any, error) {
	return map[string]any{
		"type": "ir.actions.client",
		"tag":  "reload_context",
	}, nil
}

// preferenceChangePassword opens the change.password.own wizard.
func preferenceChangePassword(c *orm.Call, _ ...any) (any, error) {
	return map[string]any{
		"type":      "ir.actions.act_window",
		"target":    "new",
		"res_model": "change.password.own",
		"view_mode": "form",
	}, nil
}

// checkPasswordConfirmation is the wizard's @api.constrains.
func checkPasswordConfirmation(c *orm.Call, _ ...any) (any, error) {
	for _, id := range c.IDs {
		newPw, _ := c.Env.Read("change.password.own", id, "new_password").(string)
		confirmPw, _ := c.Env.Read("change.password.own", id, "confirm_password").(string)
		if newPw != confirmPw {
			return nil, orm.NewUserError("The new password and its confirmation must be identical.")
		}
	}
	return nil, nil
}

// changePassword sets the current user's password from the wizard and
// asks the client to reload (the session fingerprint no longer matches,
// so the next RPC forces a fresh login, like Python's reload).
func changePassword(c *orm.Call, _ ...any) (any, error) {
	if c.Env.UID == 0 {
		return nil, orm.NewUserError("no authenticated user")
	}
	for _, id := range c.IDs {
		newPw, _ := c.Env.Read("change.password.own", id, "new_password").(string)
		hash, err := auth.HashPassword(newPw)
		if err != nil {
			return nil, err
		}
		if err := c.Env.Write("res.users", []int{c.Env.UID}, orm.Attrs{"password": hash}); err != nil {
			return nil, err
		}
		if err := c.Env.Unlink("change.password.own", []int{id}); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"type": "ir.actions.client",
		"tag":  "reload",
	}, nil
}

// computeIsCompany derives the stored is_company flag from company_type
// (Odoo exposes both; company_type is the editable source of truth here
// because static Godoo has no inverse compute).
func computeIsCompany(c *orm.Call, _ ...any) (any, error) {
	out := make(map[int]any, len(c.IDs))
	for _, id := range c.IDs {
		r := orm.Rec{Env: c.Env, Model: "res.partner", ID: id}
		out[id] = r.Str("company_type") == "company"
	}
	return out, nil
}

// computeCommercialPartnerID walks up parent_id until a company (or the
// chain root) is reached, mirroring Odoo's commercial_partner_id: a
// company is its own commercial entity, and a contact inherits the
// commercial entity of its parent chain.
func computeCommercialPartnerID(c *orm.Call, _ ...any) (any, error) {
	out := make(map[int]any, len(c.IDs))
	for _, id := range c.IDs {
		target := id
		cur := id
		for depth := 0; depth < 64; depth++ {
			r := orm.Rec{Env: c.Env, Model: "res.partner", ID: cur}
			parent := r.Int("parent_id")
			if r.Bool("is_company") || parent == 0 {
				target = cur
				break
			}
			cur = parent
		}
		out[id] = target
	}
	return out, nil
}

// computePartnerDisplayName mirrors Odoo's fallback: name, then email,
// then the model,id default.
func computePartnerDisplayName(c *orm.Call, _ ...any) (any, error) {
	out := make(map[int]any, len(c.IDs))
	for _, id := range c.IDs {
		r := orm.Rec{Env: c.Env, Model: "res.partner", ID: id}
		name := r.Str("name")
		if name == "" {
			name = r.Str("email")
		}
		if name == "" {
			name = fmt.Sprintf("res.partner,%d", id)
		}
		out[id] = name
	}
	return out, nil
}

// moduleReloadAction asks the web client to reload after a module state
// change (pending changes take effect at the next server start).
func moduleReloadAction() map[string]any {
	return map[string]any{"type": "ir.actions.client", "tag": "reload"}
}

// moduleButtonInstall implements ir.module.module.button_install: it flags
// the module (and any dependencies not yet enabled) as "to install". The
// registry is composed once at boot, so the module's models and seed become
// active on the next server start.
func moduleButtonInstall(c *orm.Call, _ ...any) (any, error) {
	for _, id := range c.IDs {
		rec, ok := c.Env.Store.Get("ir.module.module", id)
		if !ok {
			return nil, orm.NewUserError("Module record %d does not exist.", id)
		}
		name, _ := rec["name"].(string)
		if err := flagModuleToInstall(c.Env, name); err != nil {
			return nil, err
		}
	}
	return moduleReloadAction(), nil
}

// flagModuleToInstall marks name and its transitive dependencies as
// "to install" unless they are already enabled.
func flagModuleToInstall(env *orm.Env, root string) error {
	queue := []string{root}
	seen := map[string]bool{}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		deps, known := env.Reg.Available[name]
		if !known {
			return orm.NewUserError("Module %q is not available in this build.", name)
		}
		id, state, found := moduleRow(env, name)
		switch {
		case !found:
			if _, err := env.Create("ir.module.module", orm.Attrs{
				"name": name, "state": orm.ModuleToInstall,
			}); err != nil {
				return err
			}
		case state == orm.ModuleUninstalled || state == orm.ModuleToRemove:
			if err := env.Write("ir.module.module", []int{id}, orm.Attrs{
				"state": orm.ModuleToInstall,
			}); err != nil {
				return err
			}
		}
		queue = append(queue, deps...)
	}
	return nil
}

// moduleButtonUninstall implements ir.module.module.button_uninstall: an
// installed module becomes "to remove" (applied at the next boot), a
// pending "to install" module simply reverts to "uninstalled". base and
// modules required by an enabled module cannot be disabled.
func moduleButtonUninstall(c *orm.Call, _ ...any) (any, error) {
	for _, id := range c.IDs {
		rec, ok := c.Env.Store.Get("ir.module.module", id)
		if !ok {
			return nil, orm.NewUserError("Module record %d does not exist.", id)
		}
		name, _ := rec["name"].(string)
		if name == "base" {
			return nil, orm.NewUserError("The base module cannot be uninstalled.")
		}
		if _, known := c.Env.Reg.Available[name]; !known {
			return nil, orm.NewUserError("Module %q is not available in this build.", name)
		}
		state, _ := rec["state"].(string)
		switch state {
		case orm.ModuleUninstalled, orm.ModuleToRemove:
			continue
		case orm.ModuleToInstall:
			if err := c.Env.Write("ir.module.module", []int{id}, orm.Attrs{
				"state": orm.ModuleUninstalled,
			}); err != nil {
				return nil, err
			}
		case orm.ModuleInstalled:
			if req := enabledDependents(c.Env, name); len(req) > 0 {
				return nil, orm.NewUserError("Cannot uninstall %q: it is required by %s.", name, strings.Join(req, ", "))
			}
			if err := c.Env.Write("ir.module.module", []int{id}, orm.Attrs{
				"state": orm.ModuleToRemove,
			}); err != nil {
				return nil, err
			}
		}
	}
	return moduleReloadAction(), nil
}

// moduleRow finds the first ir.module.module record for name.
func moduleRow(env *orm.Env, name string) (id int, state string, found bool) {
	for _, rid := range env.Store.Search("ir.module.module", "name", name) {
		rec, ok := env.Store.Get("ir.module.module", rid)
		if !ok {
			continue
		}
		st, _ := rec["state"].(string)
		return rid, st, true
	}
	return 0, "", false
}

// enabledDependents returns the enabled (installed or to install) modules
// that depend on target, directly or transitively.
func enabledDependents(env *orm.Env, target string) []string {
	rows := map[string]string{}
	for _, rec := range env.Store.All("ir.module.module") {
		name, _ := rec["name"].(string)
		state, _ := rec["state"].(string)
		if name != "" {
			rows[name] = state
		}
	}
	var out []string
	for name, state := range rows {
		if name == target {
			continue
		}
		if state != orm.ModuleInstalled && state != orm.ModuleToInstall {
			continue
		}
		if dependsOn(env.Reg.Available, name, target) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// dependsOn reports whether from (transitively) depends on target in the
// full available-module graph.
func dependsOn(available map[string][]string, from, target string) bool {
	seen := map[string]bool{from: true}
	var walk func(name string) bool
	walk = func(name string) bool {
		for _, dep := range available[name] {
			if dep == target {
				return true
			}
			if seen[dep] {
				continue
			}
			seen[dep] = true
			if walk(dep) {
				return true
			}
		}
		return false
	}
	return walk(from)
}
