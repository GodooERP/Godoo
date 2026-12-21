package orm

import (
	"reflect"
	"testing"
)

func domainEnv(t *testing.T) *Env {
	t.Helper()
	reg, err := LoadRegistry(catalog(), []string{"sale"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	env.SeedRecord("res.partner", 1, Attrs{"name": "Ada Lovelace"})
	env.SeedRecord("res.partner", 2, Attrs{"name": "bob smith"})
	env.SeedRecord("sale.order", 10, Attrs{"partner_id": 1})
	env.SeedRecord("sale.order", 11, Attrs{"partner_id": 2})
	env.SeedRecord("sale.order.line", 20, Attrs{"order_id": 10, "qty": 2.0})
	env.SeedRecord("sale.order.line", 21, Attrs{"order_id": 10, "qty": 1.0})
	env.SeedRecord("sale.order.line", 22, Attrs{"order_id": 11, "qty": 9.0})
	return env
}

func TestDomainImplicitAndPrefix(t *testing.T) {
	env := domainEnv(t)
	cases := []struct {
		name   string
		domain []any
		want   []int
	}{
		{"empty", nil, []int{10, 11}},
		{"eq m2o", []any{[]any{"partner_id", "=", 1}}, []int{10}},
		{"eq false m2o miss", []any{[]any{"partner_id", "=", 99}}, []int{}},
		{"implicit and", []any{[]any{"partner_id", "!=", 1}, []any{"id", "!=", 99}}, []int{11}},
		{"or", []any{"|", []any{"partner_id", "=", 1}, []any{"partner_id", "=", 2}}, []int{10, 11}},
		{"not", []any{"!", []any{"partner_id", "=", 1}}, []int{11}},
		{"in", []any{[]any{"id", "in", []any{11, 55}}}, []int{11}},
		{"not in", []any{[]any{"id", "not in", []any{11}}}, []int{10}},
		{"gt", []any{[]any{"id", ">", 10}}, []int{11}},
	}
	for _, tc := range cases {
		got, err := env.SearchDomain("sale.order", tc.domain)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(got) == 0 && len(tc.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestDomainIlikeAndDotted(t *testing.T) {
	env := domainEnv(t)
	got, err := env.SearchDomain("res.partner", []any{[]any{"name", "ilike", "%ADA%"}})
	if err != nil || !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("ilike: got %v err %v", got, err)
	}
	got, err = env.SearchDomain("sale.order.line",
		[]any{[]any{"order_id.partner_id", "=", 1}})
	if err != nil || !reflect.DeepEqual(got, []int{20, 21}) {
		t.Fatalf("dotted: got %v err %v", got, err)
	}
	got, err = env.SearchDomain("sale.order.line",
		[]any{"&", []any{"order_id.partner_id", "=", 1}, []any{"qty", ">", 1.5}})
	if err != nil || !reflect.DeepEqual(got, []int{20}) {
		t.Fatalf("dotted+and: got %v err %v", got, err)
	}
}

func TestDomainChildOf(t *testing.T) {
	mod := &Module{Name: "cat", Models: []ModelDef{{
		Name: "cat",
		Fields: []FieldDef{
			{Name: "name", Type: "char"},
			{Name: "parent_id", Type: "many2one", Attrs: Attrs{"comodel": "cat"}},
		},
	}}}
	reg, err := LoadRegistry(map[string]*Module{"cat": mod}, []string{"cat"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	env.SeedRecord("cat", 1, Attrs{"name": "root"})
	env.SeedRecord("cat", 2, Attrs{"name": "mid", "parent_id": 1})
	env.SeedRecord("cat", 3, Attrs{"name": "leaf", "parent_id": 2})
	env.SeedRecord("cat", 4, Attrs{"name": "other"})
	got, err := env.SearchDomain("cat", []any{[]any{"id", "child_of", 1}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Fatalf("child_of 1 = %v, want [1 2 3]", got)
	}
}

func TestOrderIDs(t *testing.T) {
	env := domainEnv(t)
	ids := []int{1, 2}
	env.OrderIDs("res.partner", ids, "name desc")
	if !reflect.DeepEqual(ids, []int{2, 1}) {
		t.Fatalf("order name desc = %v, want [2 1]", ids)
	}
	ids = []int{2, 1}
	env.OrderIDs("res.partner", ids, "name asc")
	if !reflect.DeepEqual(ids, []int{1, 2}) {
		t.Fatalf("order name asc = %v, want [1 2]", ids)
	}
}

func TestFieldValueRelational(t *testing.T) {
	env := domainEnv(t)
	v, err := env.FieldValue("sale.order", 10, "partner_id")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v, []any{1, "Ada Lovelace"}) {
		t.Fatalf("m2o value = %#v", v)
	}
	v, err = env.FieldValue("sale.order", 10, "line_ids")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v, []int{20, 21}) {
		t.Fatalf("o2m value = %#v", v)
	}
	v, err = env.FieldValue("res.partner", 1, "order_ids")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v, []int{10}) {
		t.Fatalf("partner order_ids = %#v", v)
	}
	if _, err := env.FieldValue("res.partner", 1, "nope"); err == nil {
		t.Fatal("unknown field must error")
	}
}
