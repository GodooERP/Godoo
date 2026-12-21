package orm

import (
	"fmt"
	"strings"
	"testing"
)

func computeSubtotal(c *Call, _ ...any) (any, error) {
	out := map[int]any{}
	for _, id := range c.IDs {
		q := ToFloat(c.Env.Read(c.Model.Name, id, "qty"))
		p := ToFloat(c.Env.Read(c.Model.Name, id, "price"))
		out[id] = q * p
	}
	return out, nil
}

func computeTotal(c *Call, _ ...any) (any, error) {
	out := map[int]any{}
	for _, id := range c.IDs {
		total := 0.0
		for _, lid := range c.Env.Search("sale.order.line", "order_id", id) {
			s := ToFloat(c.Env.Read("sale.order.line", lid, "subtotal"))
			total += s
		}
		out[id] = total
	}
	return out, nil
}

// engineCatalog is the prototype catalog with compute methods registered
// on the sale models (as addComputes did in the prototype).
func engineCatalog() map[string]*Module {
	all := catalog()
	sale := all["sale"]
	for i := range sale.Models {
		switch sale.Models[i].Name {
		case "sale.order.line":
			sale.Models[i].Methods = map[string]Method{"_compute_subtotal": computeSubtotal}
		case "sale.order":
			sale.Models[i].Methods = map[string]Method{"_compute_total": computeTotal}
		}
	}
	return all
}

func mustEnv(t *testing.T) *Env {
	t.Helper()
	reg, err := LoadRegistry(engineCatalog(), []string{"sale"})
	if err != nil {
		t.Fatal(err)
	}
	return NewEnvironment(reg)
}

func mustCreate(t *testing.T, env *Env, model string, vals Attrs) int {
	t.Helper()
	id, err := env.Create(model, vals)
	if err != nil {
		t.Fatalf("create %s %v: %v", model, vals, err)
	}
	return id
}

func mustFlush(t *testing.T, env *Env) {
	t.Helper()
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
}

func TestComputeCreateAndCascade(t *testing.T) {
	env := mustEnv(t)
	env.SeedRecord("res.partner", 1, Attrs{"name": "Ada"})
	o1 := mustCreate(t, env, "sale.order", Attrs{"partner_id": 1})
	o2 := mustCreate(t, env, "sale.order", Attrs{"partner_id": 1})
	mustFlush(t, env)

	mustCreate(t, env, "sale.order.line", Attrs{"order_id": o1, "qty": 2.0, "price": 10.0})
	mustCreate(t, env, "sale.order.line", Attrs{"order_id": o1, "qty": 1.0, "price": 5.0})
	mustCreate(t, env, "sale.order.line", Attrs{"order_id": o2, "qty": 3.0, "price": 4.0})
	env.Computes = nil
	mustFlush(t, env)

	if got := env.Read("sale.order", o1, "amount_total"); got != 25.0 {
		t.Fatalf("o1 amount_total = %v, want 25", got)
	}
	if got := env.Read("sale.order", o2, "amount_total"); got != 12.0 {
		t.Fatalf("o2 amount_total = %v, want 12", got)
	}
	// Batched: subtotal computed once for all three lines, before totals.
	subIdx, totIdx := -1, -1
	for i, c := range env.Computes {
		if strings.HasPrefix(c, "sale.order.line.subtotal") && subIdx < 0 {
			subIdx = i
		}
		if strings.HasPrefix(c, "sale.order.amount_total") && totIdx < 0 {
			totIdx = i
		}
	}
	if subIdx < 0 || totIdx < 0 || subIdx > totIdx {
		t.Fatalf("compute order wrong: %v", env.Computes)
	}
}

func TestComputeWriteBatchingMoveAndUnlink(t *testing.T) {
	env := mustEnv(t)
	o1 := mustCreate(t, env, "sale.order", Attrs{})
	o2 := mustCreate(t, env, "sale.order", Attrs{})
	l1 := mustCreate(t, env, "sale.order.line", Attrs{"order_id": o1, "qty": 2.0, "price": 10.0})
	l2 := mustCreate(t, env, "sale.order.line", Attrs{"order_id": o1, "qty": 1.0, "price": 5.0})
	mustFlush(t, env)

	// Two separate writes, one Flush: subtotal runs once, batched.
	if err := env.Write("sale.order.line", []int{l1}, Attrs{"qty": 5.0}); err != nil {
		t.Fatal(err)
	}
	if err := env.Write("sale.order.line", []int{l2}, Attrs{"price": 8.0}); err != nil {
		t.Fatal(err)
	}
	env.Computes = nil
	mustFlush(t, env)
	count := 0
	for _, c := range env.Computes {
		if strings.HasPrefix(c, "sale.order.line.subtotal") {
			count++
			if !strings.Contains(c, fmt.Sprint(l1)) || !strings.Contains(c, fmt.Sprint(l2)) {
				t.Fatalf("subtotal batch must contain both lines: %s", c)
			}
		}
	}
	if count != 1 {
		t.Fatalf("subtotal must run exactly once per flush, ran %d (%v)", count, env.Computes)
	}
	if got := env.Read("sale.order", o1, "amount_total"); got != 58.0 { // 5*10 + 1*8
		t.Fatalf("o1 total after writes = %v, want 58", got)
	}

	// Move l2 to o2: both orders recompute.
	if err := env.Write("sale.order.line", []int{l2}, Attrs{"order_id": o2}); err != nil {
		t.Fatal(err)
	}
	mustFlush(t, env)
	if got := env.Read("sale.order", o1, "amount_total"); got != 50.0 {
		t.Fatalf("o1 after move = %v, want 50", got)
	}
	if got := env.Read("sale.order", o2, "amount_total"); got != 8.0 {
		t.Fatalf("o2 after move = %v, want 8", got)
	}

	// Unlink l1: o1 total drops to 0.
	if err := env.Unlink("sale.order.line", []int{l1}); err != nil {
		t.Fatal(err)
	}
	mustFlush(t, env)
	if got := env.Read("sale.order", o1, "amount_total"); got != 0.0 {
		t.Fatalf("o1 after unlink = %v, want 0", got)
	}
	if env.Read("sale.order.line", l1, "qty") != nil {
		t.Fatal("unlinked record must be gone")
	}
}

func TestCRUDValidationErrors(t *testing.T) {
	env := mustEnv(t)
	if _, err := env.Create("no.such", Attrs{}); err == nil {
		t.Fatal("create unknown model must error")
	}
	if _, err := env.Create("sale.order", Attrs{"nope": 1}); err == nil {
		t.Fatal("create unknown field must error")
	}
	id := mustCreate(t, env, "sale.order", Attrs{})
	if err := env.Write("sale.order", []int{id}, Attrs{"nope": 1}); err == nil {
		t.Fatal("write unknown field must error")
	}
	if err := env.Write("sale.order", []int{987654}, Attrs{"partner_id": 1}); err == nil {
		t.Fatal("write missing record must error")
	}
	if err := env.Write("no.such", []int{id}, Attrs{}); err == nil {
		t.Fatal("write unknown model must error")
	}
	if err := env.Unlink("no.such", []int{id}); err == nil {
		t.Fatal("unlink unknown model must error")
	}
}

func TestSearchHelper(t *testing.T) {
	env := mustEnv(t)
	o := mustCreate(t, env, "sale.order", Attrs{})
	a := mustCreate(t, env, "sale.order.line", Attrs{"order_id": o})
	b := mustCreate(t, env, "sale.order.line", Attrs{"order_id": o})
	_ = mustCreate(t, env, "sale.order.line", Attrs{"order_id": o + 999})
	got := env.Search("sale.order.line", "order_id", o)
	if len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("Search = %v, want [%d %d]", got, a, b)
	}
}

// thingModule exercises defaults, sequences and constraints.
func thingModule() *Module {
	return &Module{Name: "thingy", Models: []ModelDef{{
		Name: "thing",
		Fields: []FieldDef{
			{Name: "name", Type: "char", Attrs: Attrs{
				"default": DefaultFn(func(e *Env) any {
					return fmt.Sprintf("TH%05d", e.NextSeq("thing"))
				})}},
			{Name: "state", Type: "char", Attrs: Attrs{"default": "draft"}},
			{Name: "qty", Type: "float"},
		},
		Methods: map[string]Method{
			"check_qty": func(c *Call, _ ...any) (any, error) {
				for _, id := range c.IDs {
					q := ToFloat(c.Env.Read("thing", id, "qty"))
					if q <= 0 {
						return nil, NewUserError("qty must be positive on thing#%d", id)
					}
				}
				return nil, nil
			},
		},
		Constrains: []Constraint{{Fields: []string{"qty"}, Method: "check_qty"}},
	}}}
}

func TestDefaultsSequencesAndConstraints(t *testing.T) {
	reg, err := LoadRegistry(map[string]*Module{"thingy": thingModule()}, []string{"thingy"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	a := mustCreate(t, env, "thing", Attrs{"qty": 1.0})
	b := mustCreate(t, env, "thing", Attrs{"qty": 2.0})
	mustFlush(t, env)
	if env.Read("thing", a, "name") != "TH00001" || env.Read("thing", b, "name") != "TH00002" {
		t.Fatalf("sequence defaults wrong: %v / %v", env.Read("thing", a, "name"), env.Read("thing", b, "name"))
	}
	if env.Read("thing", a, "state") != "draft" {
		t.Fatalf("static default wrong: %v", env.Read("thing", a, "state"))
	}
	// Constraint fires on create+flush with qty <= 0.
	bad := mustCreate(t, env, "thing", Attrs{"qty": 0.0})
	if err := env.Flush(); err == nil {
		t.Fatal("constraint must reject qty=0 at flush")
	} else if !strings.Contains(err.Error(), "qty must be positive") {
		t.Fatalf("unexpected constraint error: %v", err)
	}
	// Constraint also fires on write.
	if err := env.Write("thing", []int{bad}, Attrs{"qty": -3.0}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err == nil {
		t.Fatal("constraint must reject negative qty write at flush")
	}
}
