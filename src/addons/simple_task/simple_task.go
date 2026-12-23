// Package simpletask is the Go port of the Python simple_task addon
// (odoo19_clean/addons/simple_task), written in the orm-godoo builder
// DSL style: models are Define/Fields builders over per-record Rec
// functions (see addons/todo in orm-godoo), composed into a Module by
// Addon and registered for manifest discovery in common.go. Views/data
// remain XML files seeded at boot (views.go).
package simpletask

import (
	"strings"

	"godoo/internal/orm"
)

// Module returns the simple_task addon definition.
func Module() *orm.Module {
	mod := Addon("simple_task", []string{"base"},

		Define("simple.category").Fields(
			Str("name").Required(),
			Str("complete_name").Computed(completeName, "name", "parent_id.complete_name"),
			Ref("parent_id", "simple.category"),
			Str("parent_path"),
			Many("child_ids", "simple.category", "parent_id"),
		),

		Define("simple.project").Fields(
			Str("name").Required(),
			Whole("color").Default(0),
			Ref("user_id", "res.users"),
			Pick("state", "planning", "ongoing", "on_hold", "done").Required().Default("planning"),
			Day("date_start"),
			Day("date_deadline"),
			Many("task_ids", "simple.task", "project_id"),
			Whole("task_count").Computed(taskCount, "task_ids"),
			Bool("active").Default(true),
		),

		Define("simple.tag").Fields(
			Str("name").Required(),
			Whole("color").Default(0),
		),

		Define("simple.task").Fields(
			Str("name").Required(),
			LongTextBuilder("description"),
			Pick("priority", "low", "normal", "high").Required().Default("normal"),
			Bool("done").Default(false),
			Day("deadline"),
			Ref("user_id", "res.users"),
			Bool("active").Default(true),
			Ref("project_id", "simple.project"),
			Many2Many("tag_ids", "simple.tag"),
			Many("line_ids", "simple.task.line", "task_id"),
			Pick("kanban_state", "normal", "blocked", "done").Required().Default("normal"),
			Time("planned_start"),
			Time("planned_end"),
			Number("estimate"),
			Whole("color").Default(0),
			// Binary attachments storage is deferred; fields exist so
			// views/specs referencing them resolve.
			Binary("photo"),
			Binary("document"),
			Str("document_filename"),
		),

		Define("simple.task.line").Fields(
			Ref("task_id", "simple.task").Required(),
			Str("name").Required(),
			Number("qty").Default(1.0),
			Number("price_unit").Default(0.0),
			Ref("currency_id", "res.currency"),
			Monetary("subtotal").Computed(subtotal, "qty", "price_unit").
				Attrs("currency_field", "currency_id"),
		),
	)
	// Enabled by default on a fresh database (the reference business demo);
	// the persisted ir.module.module state can still disable it.
	mod.AutoInstall = true
	return mod
}

// completeName walks the parent chain by name, so it is correct
// regardless of whether parents in the same batch have been recomputed
// yet.
func completeName(r Rec) any {
	var parts []string
	seen := map[int]bool{}
	for cur := r; cur.ID != 0 && !seen[cur.ID]; cur = cur.Follow("parent_id") {
		seen[cur.ID] = true
		parts = append([]string{cur.Str("name")}, parts...)
	}
	return strings.Join(parts, " / ")
}

// taskCount returns the number of tasks linked to a project.
func taskCount(r Rec) any { return len(r.Rel("task_ids")) }

// subtotal multiplies quantity by unit price.
func subtotal(r Rec) any { return r.Num("qty") * r.Num("price_unit") }
