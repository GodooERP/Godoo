package orm

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func suffix(s string) Method {
	return func(c *Call, a ...any) (any, error) {
		base, err := c.InvokeSuper(a...)
		if err != nil {
			return nil, err
		}
		return base.(string) + s, nil
	}
}

// catalog mirrors the go_sale prototype demo: base (mail.thread mixin +
// res.partner), sale (extends res.partner, new sale.order mixing in
// mail.thread, sale.order.line with computes), sale_vip, sale_broken.
func catalog() map[string]*Module {
	base := &Module{Name: "base", Models: []ModelDef{
		{
			Name: "mail.thread",
			Fields: []FieldDef{
				{Name: "message_count", Type: "integer", Attrs: Attrs{"default": 0}},
			},
			Methods: map[string]Method{
				"log": func(c *Call, a ...any) (any, error) {
					return fmt.Sprintf("[log %s#%d] %v", c.Model.Name, c.IDs[0], a[0]), nil
				},
			},
		},
		{
			Name: "res.partner",
			Fields: []FieldDef{
				{Name: "name", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "kind", Type: "selection", Attrs: Attrs{"selection": []string{"person", "company"}}},
			},
			Methods: map[string]Method{"display": func(c *Call, _ ...any) (any, error) {
				return "Partner: " + fmt.Sprint(c.Get("name")), nil
			}},
		},
	}}

	sale := &Module{Name: "sale", Depends: []string{"base"}, Models: []ModelDef{
		{
			Inherit: []string{"res.partner"},
			Fields: []FieldDef{
				{Name: "kind", Attrs: Attrs{"selection_add": []string{"customer"}}},
				{Name: "order_ids", Type: "one2many",
					Attrs: Attrs{"comodel": "sale.order", "inverse": "partner_id"}},
			},
			Methods: map[string]Method{"display": suffix(" [customer]")},
		},
		{
			Name:    "sale.order",
			Inherit: []string{"mail.thread"},
			Fields: []FieldDef{
				{Name: "partner_id", Type: "many2one", Attrs: Attrs{"comodel": "res.partner"}},
				{Name: "line_ids", Type: "one2many",
					Attrs: Attrs{"comodel": "sale.order.line", "inverse": "order_id"}},
				{Name: "amount_total", Type: "float", Attrs: Attrs{
					"compute": "_compute_total", "store": true,
					"depends": []string{"line_ids.subtotal"}}},
			},
		},
		{
			Name: "sale.order.line",
			Fields: []FieldDef{
				{Name: "order_id", Type: "many2one", Attrs: Attrs{"comodel": "sale.order"}},
				{Name: "qty", Type: "float"},
				{Name: "price", Type: "float"},
				{Name: "subtotal", Type: "float", Attrs: Attrs{
					"compute": "_compute_subtotal", "store": true,
					"depends": []string{"qty", "price"}}},
			},
		},
	}}

	vip := &Module{Name: "sale_vip", Depends: []string{"sale"}, Models: []ModelDef{{
		Inherit: []string{"res.partner"},
		Fields: []FieldDef{
			{Name: "name", Attrs: Attrs{"tracking": true}},
		},
		Methods: map[string]Method{"display": suffix(" *VIP*")},
	}}}

	broken := &Module{Name: "sale_broken", Depends: []string{"sale"}, Models: []ModelDef{{
		Inherit: []string{"sale.order"},
		Fields: []FieldDef{
			{Name: "margin", Type: "float", Attrs: Attrs{"depends": []string{"line_ids.cost"}}},
		},
	}}}

	return map[string]*Module{
		"base": base, "sale": sale, "sale_vip": vip, "sale_broken": broken,
	}
}

func mustLoad(t *testing.T, install ...string) *Registry {
	t.Helper()
	reg, err := LoadRegistry(catalog(), install)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestToposortAndLoadedOrder(t *testing.T) {
	reg := mustLoad(t, "sale_vip")
	if !reflect.DeepEqual(reg.Loaded, []string{"base", "sale", "sale_vip"}) {
		t.Fatalf("Loaded = %v", reg.Loaded)
	}
}

func TestUnknownModuleAndCycle(t *testing.T) {
	if _, err := LoadRegistry(catalog(), []string{"nope"}); err == nil {
		t.Fatal("expected unknown module error")
	}
	a := &Module{Name: "a", Depends: []string{"b"}}
	b := &Module{Name: "b", Depends: []string{"a"}}
	if _, err := LoadRegistry(map[string]*Module{"a": a, "b": b}, []string{"a"}); err == nil ||
		!strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}

func TestExtensionSelectionAddAndPartialRedefinition(t *testing.T) {
	reg := mustLoad(t, "sale_vip")
	p := reg.Models["res.partner"]
	sel, _ := p.Fields["kind"].Attrs["selection"].([]string)
	if !reflect.DeepEqual(sel, []string{"person", "company", "customer"}) {
		t.Fatalf("selection = %v", sel)
	}
	if p.Fields["kind"].Type != "selection" {
		t.Fatalf("kind type must be kept on partial redefinition, got %q", p.Fields["kind"].Type)
	}
	if p.Fields["name"].Attrs["tracking"] != true || p.Fields["name"].Attrs["required"] != true {
		t.Fatalf("partial redefinition must merge attrs: %v", p.Fields["name"].Attrs)
	}
	if !reflect.DeepEqual(p.Fields["name"].Touched, []string{"base", "sale_vip"}) {
		t.Fatalf("Touched = %v", p.Fields["name"].Touched)
	}
	if _, ok := p.Fields["order_ids"]; !ok {
		t.Fatal("sale must add order_ids to res.partner")
	}
	if !reflect.DeepEqual(p.MethodChain("display"), []string{"base", "sale", "sale_vip"}) {
		t.Fatalf("display chain = %v", p.MethodChain("display"))
	}
}

func TestMixinCopiesFieldsAndMethods(t *testing.T) {
	reg := mustLoad(t, "sale")
	o := reg.Models["sale.order"]
	if _, ok := o.Fields["message_count"]; !ok {
		t.Fatal("mixin field message_count not copied to sale.order")
	}
	env := NewEnvironment(reg)
	env.SeedRecord("sale.order", 7, Attrs{})
	out, err := env.Invoke("sale.order", []int{7}, "log", "confirmed")
	if err != nil {
		t.Fatal(err)
	}
	if out != "[log sale.order#7] confirmed" {
		t.Fatalf("mixin method dispatch = %v", out)
	}
}

func TestSuperChainDispatch(t *testing.T) {
	reg := mustLoad(t, "sale_vip")
	env := NewEnvironment(reg)
	env.SeedRecord("res.partner", 1, Attrs{"name": "Ada"})
	out, err := env.Invoke("res.partner", []int{1}, "display")
	if err != nil {
		t.Fatal(err)
	}
	if out != "Partner: Ada [customer] *VIP*" {
		t.Fatalf("display = %v", out)
	}
	// Without sale_vip installed the outer layer is absent.
	reg2 := mustLoad(t, "sale")
	env2 := NewEnvironment(reg2)
	env2.SeedRecord("res.partner", 1, Attrs{"name": "Ada"})
	out, _ = env2.Invoke("res.partner", []int{1}, "display")
	if out != "Partner: Ada [customer]" {
		t.Fatalf("display (base+sale) = %v", out)
	}
}

func TestDependsValidationAndBrokenModule(t *testing.T) {
	// Valid depends paths load (sale in setUp via mustLoad above).
	mustLoad(t, "sale")
	if _, err := LoadRegistry(catalog(), []string{"sale_broken"}); err == nil ||
		!strings.Contains(err.Error(), "line_ids.cost") {
		t.Fatalf("expected depends validation error for line_ids.cost, got %v", err)
	}
}

func TestCircularComputeDependency(t *testing.T) {
	mod := &Module{Name: "cyc", Models: []ModelDef{{
		Name: "x",
		Fields: []FieldDef{
			{Name: "a", Type: "float", Attrs: Attrs{"compute": "_ca", "depends": []string{"b"}}},
			{Name: "b", Type: "float", Attrs: Attrs{"compute": "_cb", "depends": []string{"a"}}},
		},
	}}}
	if _, err := LoadRegistry(map[string]*Module{"cyc": mod}, []string{"cyc"}); err == nil ||
		!strings.Contains(err.Error(), "circular") {
		t.Fatalf("expected circular compute error, got %v", err)
	}
}

func TestExtensionOfUnknownModelAndEmptyDef(t *testing.T) {
	ext := &Module{Name: "ext", Models: []ModelDef{{
		Inherit: []string{"no.such.model"},
	}}}
	if _, err := LoadRegistry(map[string]*Module{"ext": ext}, []string{"ext"}); err == nil {
		t.Fatal("expected extends-unknown-model error")
	}
	empty := &Module{Name: "empty", Models: []ModelDef{{}}}
	if _, err := LoadRegistry(map[string]*Module{"empty": empty}, []string{"empty"}); err == nil {
		t.Fatal("expected neither _name nor _inherit error")
	}
}

func TestFieldDSLHelpers(t *testing.T) {
	if f := Char("name", Attrs{"required": true}); f.Type != "char" || f.Attrs["required"] != true {
		t.Fatalf("Char = %+v", f)
	}
	if f := Many2one("partner_id", "res.partner", nil); f.Attrs["comodel"] != "res.partner" {
		t.Fatalf("Many2one = %+v", f)
	}
	if f := One2many("line_ids", "sale.order.line", "order_id", nil); f.Attrs["inverse"] != "order_id" {
		t.Fatalf("One2many = %+v", f)
	}
	if f := Selection("kind", []string{"a"}, nil); !reflect.DeepEqual(f.Attrs["selection"], []string{"a"}) {
		t.Fatalf("Selection = %+v", f)
	}
	c := Computed("_compute_total", "line_ids.subtotal")
	if c["compute"] != "_compute_total" || c["store"] != true {
		t.Fatalf("Computed = %v", c)
	}
}

func TestDump(t *testing.T) {
	out := mustLoad(t, "sale_vip").Dump("res.partner")
	for _, want := range []string{"model res.partner", "base -> sale -> sale_vip", "display"} {
		if !strings.Contains(out, want) {
			t.Fatalf("Dump missing %q:\n%s", want, out)
		}
	}
}
