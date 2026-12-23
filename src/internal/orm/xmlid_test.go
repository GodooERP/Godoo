package orm

import (
	"strings"
	"testing"
)

func xmlidTestEnv(t *testing.T) *Env {
	t.Helper()
	base := &Module{Name: "base", Models: []ModelDef{
		{
			Name: "ir.model.data",
			Fields: []FieldDef{
				{Name: "module", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "name", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "model", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "res_id", Type: "integer"},
				{Name: "complete_name", Type: "char"},
				{Name: "noupdate", Type: "boolean", Attrs: Attrs{"default": false}},
			},
		},
		{Name: "demo.item", Fields: []FieldDef{{Name: "name", Type: "char"}}},
	}}
	reg, err := LoadRegistry(map[string]*Module{"base": base}, []string{"base"})
	if err != nil {
		t.Fatal(err)
	}
	return NewEnvironment(reg)
}

func TestSplitXMLID(t *testing.T) {
	cases := []struct {
		in, module, name string
		ok               bool
	}{
		{"base.user_admin", "base", "user_admin", true},
		{"a.b.c", "a", "b.c", true},
		{"nodot", "", "", false},
		{".x", "", "", false},
		{"x.", "", "", false},
		{"", "", "", false},
	}
	for _, c := range cases {
		module, name, ok := SplitXMLID(c.in)
		if module != c.module || name != c.name || ok != c.ok {
			t.Errorf("SplitXMLID(%q) = %q, %q, %v; want %q, %q, %v",
				c.in, module, name, ok, c.module, c.name, c.ok)
		}
	}
}

func TestXMLIDSetLookupRefAndReverse(t *testing.T) {
	env := xmlidTestEnv(t)
	a, err := env.Create("demo.item", Attrs{"name": "A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := env.Create("demo.item", Attrs{"name": "B"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("demo", "item_a", "demo.item", a, false); err != nil {
		t.Fatal(err)
	}
	row, ok := env.LookupXMLID("demo.item_a")
	if !ok || row.Model != "demo.item" || row.ResID != a || row.NoUpdate || row.Full() != "demo.item_a" {
		t.Fatalf("LookupXMLID = %+v ok=%v", row, ok)
	}
	model, id, err := env.Ref("demo.item_a")
	if err != nil || model != "demo.item" || id != a {
		t.Fatalf("Ref = %q, %d, %v", model, id, err)
	}
	back, ok := env.XMLIDFor("demo.item", a)
	if !ok || back.Full() != "demo.item_a" {
		t.Fatalf("XMLIDFor = %+v ok=%v", back, ok)
	}

	// Idempotent: same binding writes nothing new.
	if err := env.SetXMLID("demo", "item_a", "demo.item", a, false); err != nil {
		t.Fatal(err)
	}
	if n := len(env.Store.All("ir.model.data")); n != 1 {
		t.Fatalf("xmlid rows after idempotent set = %d, want 1", n)
	}
	// Re-pointing updates the existing row in place.
	if err := env.SetXMLID("demo", "item_a", "demo.item", b, true); err != nil {
		t.Fatal(err)
	}
	if n := len(env.Store.All("ir.model.data")); n != 1 {
		t.Fatalf("xmlid rows after re-point = %d, want 1", n)
	}
	row, _ = env.LookupXMLID("demo.item_a")
	if row.ResID != b || !row.NoUpdate {
		t.Fatalf("re-pointed row = %+v, want res_id %d noupdate", row, b)
	}
	if back, ok := env.XMLIDFor("demo.item", a); ok {
		t.Fatalf("old target still has xmlid %q", back.Full())
	}

	// Validation errors.
	if err := env.SetXMLID("", "x", "demo.item", a, false); err == nil {
		t.Fatal("SetXMLID with empty module must fail")
	}
	if err := env.SetXMLID("demo", "ghost", "demo.item", 987654, false); err == nil ||
		!strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("SetXMLID missing target err = %v", err)
	}
	if _, _, err := env.Ref("demo.missing"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("Ref missing err = %v", err)
	}
	if _, _, err := env.Ref("nodot"); err == nil {
		t.Fatal("Ref without module prefix must fail")
	}
	// A stale identifier (target deleted out-of-band) fails Ref but still
	// resolves by LookupXMLID.
	if err := env.Store.Delete("demo.item", b); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.Ref("demo.item_a"); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("Ref stale target err = %v", err)
	}
	if _, ok := env.LookupXMLID("demo.item_a"); !ok {
		t.Fatal("LookupXMLID must not require the target record")
	}
}

func TestXMLIDForIsDeterministic(t *testing.T) {
	env := xmlidTestEnv(t)
	item, err := env.Create("demo.item", Attrs{"name": "A"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("zeta", "z", "demo.item", item, false); err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("alpha", "a", "demo.item", item, false); err != nil {
		t.Fatal(err)
	}
	got, ok := env.XMLIDFor("demo.item", item)
	if !ok || got.Full() != "alpha.a" {
		t.Fatalf("XMLIDFor = %q ok=%v, want lexicographically smallest alpha.a", got.Full(), ok)
	}
}

func TestXMLIDRequiresModelLoaded(t *testing.T) {
	reg, err := LoadRegistry(map[string]*Module{
		"base": {Name: "base", Models: []ModelDef{{Name: "demo.item", Fields: []FieldDef{{Name: "name", Type: "char"}}}}},
	}, []string{"base"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	item, err := env.Create("demo.item", Attrs{"name": "A"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := env.LookupXMLID("demo.item_a"); ok {
		t.Fatal("LookupXMLID without ir.model.data must report not found")
	}
	if _, ok := env.XMLIDFor("demo.item", item); ok {
		t.Fatal("XMLIDFor without ir.model.data must report not found")
	}
	if err := env.SetXMLID("demo", "item_a", "demo.item", item, false); err == nil ||
		!strings.Contains(err.Error(), "ir.model.data") {
		t.Fatalf("SetXMLID without ir.model.data err = %v", err)
	}
}
