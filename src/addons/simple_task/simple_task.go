// Package simpletask is the Go port of the Python simple_task addon
// (odoo19_clean/addons/simple_task), written in the go_sale module idiom:
// models and computes as Go values, views/data as XML files seeded at boot.
package simpletask

import "godoo/internal/orm"

// Module returns the simple_task addon definition.
func Module() *orm.Module {
	return &orm.Module{Name: "simple_task", Depends: []string{"base"}, Models: []orm.ModelDef{
		{
			Name: "simple.category",
			Fields: []orm.FieldDef{
				orm.Char("name", orm.Attrs{"required": true}),
				{Name: "complete_name", Type: "char", Attrs: orm.Computed("_compute_complete_name", "name", "parent_id.complete_name")},
				orm.Many2one("parent_id", "simple.category", nil),
				orm.Char("parent_path", nil),
				orm.One2many("child_ids", "simple.category", "parent_id", nil),
			},
			Methods: map[string]orm.Method{"_compute_complete_name": computeCompleteName},
		},
		{
			Name: "simple.project",
			Fields: []orm.FieldDef{
				orm.Char("name", orm.Attrs{"required": true}),
				orm.Integer("color", orm.Attrs{"default": 0}),
				orm.Many2one("user_id", "res.users", nil),
				orm.Selection("state", []string{"planning", "ongoing", "on_hold", "done"},
					orm.Attrs{"required": true, "default": "planning"}),
				orm.Date("date_start", nil),
				orm.Date("date_deadline", nil),
				orm.One2many("task_ids", "simple.task", "project_id", nil),
				{Name: "task_count", Type: "integer", Attrs: orm.Attrs{
					"compute": "_compute_task_count", "depends": []string{"task_ids"}}},
				orm.Boolean("active", orm.Attrs{"default": true}),
			},
			Methods: map[string]orm.Method{"_compute_task_count": computeTaskCount},
		},
		{
			Name: "simple.tag",
			Fields: []orm.FieldDef{
				orm.Char("name", orm.Attrs{"required": true}),
				orm.Integer("color", orm.Attrs{"default": 0}),
			},
		},
		{
			Name: "simple.task",
			Fields: []orm.FieldDef{
				orm.Char("name", orm.Attrs{"required": true}),
				orm.Text("description", nil),
				orm.Selection("priority", []string{"low", "normal", "high"},
					orm.Attrs{"required": true, "default": "normal"}),
				orm.Boolean("done", orm.Attrs{"default": false}),
				orm.Date("deadline", nil),
				orm.Many2one("user_id", "res.users", nil),
				orm.Boolean("active", orm.Attrs{"default": true}),
				orm.Many2one("project_id", "simple.project", nil),
				{Name: "tag_ids", Type: "many2many", Attrs: orm.Attrs{"comodel": "simple.tag"}},
				orm.One2many("line_ids", "simple.task.line", "task_id", nil),
				orm.Selection("kanban_state", []string{"normal", "blocked", "done"},
					orm.Attrs{"required": true, "default": "normal"}),
				orm.Datetime("planned_start", nil),
				orm.Datetime("planned_end", nil),
				orm.Float("estimate", nil),
				orm.Integer("color", orm.Attrs{"default": 0}),
				// Binary attachments storage is deferred; fields exist so
				// views/specs referencing them resolve.
				{Name: "photo", Type: "binary"},
				{Name: "document", Type: "binary"},
				orm.Char("document_filename", nil),
			},
		},
		{
			Name: "simple.task.line",
			Fields: []orm.FieldDef{
				orm.Many2one("task_id", "simple.task", orm.Attrs{"required": true}),
				orm.Char("name", orm.Attrs{"required": true}),
				orm.Float("qty", orm.Attrs{"default": 1.0}),
				orm.Float("price_unit", orm.Attrs{"default": 0.0}),
				orm.Many2one("currency_id", "res.currency", nil),
				{Name: "subtotal", Type: "monetary", Attrs: orm.With(
					orm.Computed("_compute_subtotal", "qty", "price_unit"),
					"currency_field", "currency_id")},
			},
			Methods: map[string]orm.Method{"_compute_subtotal": computeSubtotal},
		},
	}}
}
