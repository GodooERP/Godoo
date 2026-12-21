// Package base is the framework's minimal system module, written in the
// go_sale idiom. It defines only the models the web layer needs to boot
// (users/companies); full base features arrive with business modules.
package base

import (
	"fmt"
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
	return &orm.Module{Name: "base", Models: []orm.ModelDef{
		{
			Name: "res.currency",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "symbol", Type: "char"},
				{Name: "active", Type: "boolean", Attrs: orm.Attrs{"default": true}},
			},
		},
		{
			Name: "res.company",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char", Attrs: orm.Attrs{"required": true}},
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
			Name: "ir.module.module",
			Fields: []orm.FieldDef{
				{Name: "name", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "state", Type: "char", Attrs: orm.Attrs{"default": "uninstalled"}},
				{Name: "latest_version", Type: "char"},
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
			Name: "res.users",
			Fields: []orm.FieldDef{
				{Name: "login", Type: "char", Attrs: orm.Attrs{"required": true}},
				{Name: "password", Type: "char"},
				{Name: "name", Type: "char"},
				{Name: "lang", Type: "char", Attrs: orm.Attrs{"default": "en_US"}},
				{Name: "active", Type: "boolean", Attrs: orm.Attrs{"default": true}},
				{Name: "company_id", Type: "many2one", Attrs: orm.Attrs{"comodel": "res.company"}},
				{Name: "partner_id", Type: "many2one", Attrs: orm.Attrs{"comodel": "res.partner"}},
				{Name: "tz", Type: "char", Attrs: orm.Attrs{"default": "UTC"}},
				{Name: "tz_offset", Type: "char", Attrs: orm.Computed("_compute_tz_offset", "tz")},
				// Image fields (image mixin in Python); values are binary
				// data/URLs later — present so web_read specs succeed.
				{Name: "avatar_128", Type: "image"},
				{Name: "avatar_256", Type: "image"},
				{Name: "avatar_512", Type: "image"},
				{Name: "avatar_1024", Type: "image"},
				{Name: "image_1920", Type: "image"},
				// Preferences-form fields (email/phone/signature are
				// partner-related in Python; plain fields here).
				{Name: "email", Type: "char"},
				{Name: "phone", Type: "char"},
				{Name: "signature", Type: "text"},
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
	}}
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
