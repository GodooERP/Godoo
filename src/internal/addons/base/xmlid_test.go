package base

import (
	"strings"
	"testing"

	"godoo/internal/orm"
)

// TestXMLIDUniqueConstraint: ir.model.data enforces one row per
// (module, name), like Odoo's unique(module, name) SQL constraint.
func TestXMLIDUniqueConstraint(t *testing.T) {
	env := orm.NewEnvironment(testRegistry(t))
	company, err := env.Create("res.company", orm.Attrs{"name": "C"})
	if err != nil {
		t.Fatal(err)
	}
	vals := orm.Attrs{
		"module": "demo", "name": "same", "model": "res.company", "res_id": company,
	}
	if _, err := env.Create("ir.model.data", vals); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Create("ir.model.data", vals); err != nil {
		t.Fatal(err)
	}
	err = env.Flush()
	if err == nil || !strings.Contains(err.Error(), "demo.same") {
		t.Fatalf("duplicate xmlid Flush err = %v, want unique violation for demo.same", err)
	}

	// Different module/name pairs remain valid.
	env2 := orm.NewEnvironment(testRegistry(t))
	if _, err := env2.Create("ir.model.data", orm.Attrs{
		"module": "demo", "name": "a", "model": "res.company", "res_id": company,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env2.Create("ir.model.data", orm.Attrs{
		"module": "other", "name": "a", "model": "res.company", "res_id": company,
	}); err != nil {
		t.Fatal(err)
	}
	if err := env2.Flush(); err != nil {
		t.Fatalf("distinct xmlids failed constraint: %v", err)
	}
}
