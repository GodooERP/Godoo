package orm

import (
	"reflect"
	"strings"
	"testing"
)

func extraDomainEnv(t *testing.T) *Env {
	t.Helper()
	mod := &Module{Name: "probe", Models: []ModelDef{
		{
			Name: "probe.tag",
			Fields: []FieldDef{
				{Name: "name", Type: "char"},
			},
		},
		{
			Name: "probe.item",
			Fields: []FieldDef{
				{Name: "name", Type: "char"},
				{Name: "qty", Type: "float"},
				{Name: "active", Type: "boolean"},
				{Name: "parent_id", Type: "many2one", Attrs: Attrs{"comodel": "probe.item"}},
				{Name: "child_ids", Type: "one2many", Attrs: Attrs{"comodel": "probe.item", "inverse": "parent_id"}},
				{Name: "tag_ids", Type: "many2many", Attrs: Attrs{"comodel": "probe.tag"}},
			},
		},
	}}
	reg, err := LoadRegistry(map[string]*Module{"probe": mod}, []string{"probe"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	env.SeedRecord("probe.tag", 1, Attrs{"name": "red"})
	env.SeedRecord("probe.tag", 2, Attrs{"name": "blue"})
	env.SeedRecord("probe.item", 1, Attrs{"name": "root", "qty": 1.0, "active": true, "tag_ids": []int{1}})
	env.SeedRecord("probe.item", 2, Attrs{"name": "child", "qty": 2.5, "active": true, "parent_id": 1, "tag_ids": []int{2}})
	env.SeedRecord("probe.item", 3, Attrs{"name": "other", "qty": 0.0, "active": false, "parent_id": 1, "tag_ids": []int{1, 2}})
	env.SeedRecord("probe.item", 4, Attrs{"name": "orphan", "qty": 0.0})
	return env
}

func TestDomainLeafOperatorsExhaustive(t *testing.T) {
	env := extraDomainEnv(t)
	cases := []struct {
		name   string
		domain []any
		want   []int
	}{
		{"eq string", []any{[]any{"name", "=", "child"}}, []int{2}},
		{"ne string", []any{[]any{"name", "!=", "child"}}, []int{1, 3, 4}},
		{"lt float", []any{[]any{"qty", "<", 2.5}}, []int{1, 3, 4}},
		{"le float", []any{[]any{"qty", "<=", 2.5}}, []int{1, 2, 3, 4}},
		{"gt float", []any{[]any{"qty", ">", 1.0}}, []int{2}},
		{"ge float", []any{[]any{"qty", ">=", 1.0}}, []int{1, 2}},
		{"eq numeric cross type", []any{[]any{"qty", "=", 1}}, []int{1}},
		{"eq boolean true", []any{[]any{"active", "=", true}}, []int{1, 2}},
		{"eq boolean false", []any{[]any{"active", "=", false}}, []int{3, 4}},
		{"eq missing field is false", []any{[]any{"active", "=", false}, []any{"name", "=", "orphan"}}, []int{4}},
		{"in mixed types", []any{[]any{"qty", "in", []any{1, 2.5}}}, []int{1, 2}},
		{"not in", []any{[]any{"qty", "not in", []any{0, 1.0}}}, []int{2}},
		{"like wildcard", []any{[]any{"name", "like", "ch%d"}}, []int{2}},
		{"ilike case", []any{[]any{"name", "ilike", "ROOT"}}, []int{1}},
		{"not like", []any{[]any{"name", "not like", "%r%"}}, []int{2}},
		{"not ilike", []any{[]any{"name", "not ilike", "%R%"}}, []int{2}},
		{"=like", []any{[]any{"name", "=like", "o%"}}, []int{3, 4}},
		{"=ilike", []any{[]any{"name", "=ilike", "C%"}}, []int{2}},
		{"m2o eq display pair", []any{[]any{"parent_id", "=", []any{1, "root"}}}, []int{2, 3}},
		{"m2o false empty", []any{[]any{"parent_id", "=", false}}, []int{1, 4}},
		{"m2m dotted path", []any{[]any{"tag_ids.name", "=", "red"}}, []int{1, 3}},
		{"o2m dotted path any", []any{[]any{"child_ids.name", "=", "child"}}, []int{1}},
		{"not plus or", []any{"!", "|", []any{"name", "=", "root"}, []any{"name", "=", "child"}}, []int{3, 4}},
		{"nested and or", []any{"&", "|", []any{"qty", ">=", 2.5}, []any{"active", "=", false}, []any{"id", ">", 1}}, []int{2, 3, 4}},
		{"id comparison", []any{[]any{"id", ">", 2}}, []int{3, 4}},
		{"unknown operator never matches", []any{[]any{"name", "wat", "root"}}, []int{}},
		{"parent_of ancestors", []any{[]any{"id", "parent_of", 2}}, []int{1, 2}},
		{"child_of list targets", []any{[]any{"id", "child_of", []any{1, 4}}}, []int{1, 2, 3, 4}},
		{"child_of m2o field", []any{[]any{"parent_id", "child_of", 1}}, []int{2, 3}},
		{"empty domain all", nil, []int{1, 2, 3, 4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := env.SearchDomain("probe.item", tc.domain)
			if err != nil {
				t.Fatalf("SearchDomain(%v): %v", tc.domain, err)
			}
			if got == nil {
				got = []int{}
			}
			if len(tc.want) == 0 && len(got) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SearchDomain(%v) = %v, want %v", tc.domain, got, tc.want)
			}
		})
	}
}

func TestDomainParseErrors(t *testing.T) {
	env := extraDomainEnv(t)
	cases := []struct {
		name   string
		domain []any
		want   string
	}{
		{"unknown model", nil, "unknown model"},
		{"missing operand", []any{"&", []any{"name", "=", "x"}}, "unexpected end"},
		{"bad leaf length", []any{[]any{"name", "="}}, "3 items"},
		{"empty leaf field", []any{[]any{"", "=", 1}}, "invalid domain leaf"},
		{"empty leaf operator", []any{[]any{"name", "", 1}}, "invalid domain leaf"},
		{"unknown operator token", []any{"?"}, "unknown domain operator"},
		{"invalid token type", []any{3}, "invalid domain token"},
		{"prefix not missing operand", []any{"!"}, "unexpected end"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := "probe.item"
			if tc.name == "unknown model" {
				model = "no.such"
			}
			_, err := env.SearchDomain(model, tc.domain)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestOrderIDsMultiTermAndFallbacks(t *testing.T) {
	env := extraDomainEnv(t)

	ids := []int{4, 2, 1, 3}
	env.OrderIDs("probe.item", ids, "")
	if !reflect.DeepEqual(ids, []int{1, 2, 3, 4}) {
		t.Fatalf("empty order = %v, want ascending ids", ids)
	}

	ids = []int{1, 2, 3, 4}
	env.OrderIDs("probe.item", ids, "parent_id asc, name desc")
	// Missing parent (nil) sorts before id 1 under string comparison.
	if len(ids) != 4 {
		t.Fatalf("order changed length: %v", ids)
	}

	ids = []int{1, 2, 3}
	env.OrderIDs("probe.item", ids, "qty desc")
	if !reflect.DeepEqual(ids, []int{2, 1, 3}) {
		t.Fatalf("qty desc = %v, want [2 1 3]", ids)
	}

	ids = []int{1, 2, 3}
	env.OrderIDs("probe.item", ids, "tag_ids.name desc")
	if len(ids) != 3 {
		t.Fatalf("dotted order changed length: %v", ids)
	}
}

func TestDisplayNameFallbacksAndFieldValue(t *testing.T) {
	env := extraDomainEnv(t)
	env.SeedRecord("probe.item", 10, Attrs{"display_name": "Shown"})
	env.SeedRecord("probe.item", 11, Attrs{"name": "", "display_name": "Fallback"})

	if got := env.DisplayName("probe.item", 1); got != "root" {
		t.Fatalf("DisplayName(name) = %q", got)
	}
	if got := env.DisplayName("probe.item", 10); got != "Shown" {
		t.Fatalf("DisplayName(display_name) = %q", got)
	}
	if got := env.DisplayName("probe.item", 11); got != "Fallback" {
		t.Fatalf("DisplayName(empty name) = %q", got)
	}
	if got := env.DisplayName("probe.item", 999); got != "probe.item,999" {
		t.Fatalf("DisplayName(missing) = %q", got)
	}

	if v, err := env.FieldValue("probe.item", 4, "id"); err != nil || v != 4 {
		t.Fatalf("FieldValue(id) = %v, %v", v, err)
	}
	if v, err := env.FieldValue("probe.item", 4, "active"); err != nil || v != false {
		t.Fatalf("missing scalar must be false, got %#v (%v)", v, err)
	}
	if v, err := env.FieldValue("probe.item", 2, "tag_ids"); err != nil || !reflect.DeepEqual(v, []int{2}) {
		t.Fatalf("m2m FieldValue = %#v (%v)", v, err)
	}
	if v, err := env.FieldValue("probe.item", 4, "child_ids"); err != nil || !reflect.DeepEqual(v, []int{}) {
		t.Fatalf("empty o2m FieldValue = %#v (%v)", v, err)
	}
	if v, err := env.FieldValue("probe.item", 4, "parent_id"); err != nil || v != false {
		t.Fatalf("empty m2o must be false, got %#v (%v)", v, err)
	}
	if _, err := env.FieldValue("probe.item", 999, "name"); err == nil {
		t.Fatal("missing record must error")
	}
	if _, err := env.FieldValue("no.such", 1, "name"); err == nil {
		t.Fatal("unknown model must error")
	}
}
