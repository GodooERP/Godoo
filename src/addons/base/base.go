// Package base is the framework's minimal system module, written in the
// go_sale idiom. It defines only the models the web layer needs to boot
// (users/companies); full base features arrive with business modules.
package base

import "godoo/internal/orm"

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
				// Image fields (image mixin in Python); values are binary
				// data/URLs later — present so web_read specs succeed.
				{Name: "avatar_128", Type: "image"},
				{Name: "avatar_256", Type: "image"},
				{Name: "avatar_512", Type: "image"},
				{Name: "avatar_1024", Type: "image"},
			},
		},
	}}
}
