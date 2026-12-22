package orm

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

type hookStore struct {
	*MemoryStore
	failNextID bool
	failPut    bool
	failDelete bool
	failSeq    bool
}

func (s *hookStore) NextID(model string) (int, error) {
	if s.failNextID {
		return 0, errors.New("nextid failed")
	}
	return s.MemoryStore.NextID(model)
}

func (s *hookStore) Put(model string, id int, vals Attrs) error {
	if s.failPut {
		return errors.New("put failed")
	}
	return s.MemoryStore.Put(model, id, vals)
}

func (s *hookStore) Delete(model string, id int) error {
	if s.failDelete {
		return errors.New("delete failed")
	}
	return s.MemoryStore.Delete(model, id)
}

func (s *hookStore) NextSeq(code string) (int, error) {
	if s.failSeq {
		return 0, errors.New("seq failed")
	}
	return s.MemoryStore.NextSeq(code)
}

func TestStoreErrorsPropagate(t *testing.T) {
	reg, err := LoadRegistry(engineCatalog(), []string{"sale"})
	if err != nil {
		t.Fatal(err)
	}
	base := NewMemoryStore()
	hs := &hookStore{MemoryStore: base}
	env := NewEnvironmentWithStore(reg, hs)

	hs.failNextID = true
	if _, err := env.Create("sale.order", Attrs{}); err == nil || !strings.Contains(err.Error(), "nextid") {
		t.Fatalf("Create NextID error = %v", err)
	}
	hs.failNextID = false

	hs.failPut = true
	if _, err := env.Create("sale.order", Attrs{}); err == nil || !strings.Contains(err.Error(), "put failed") {
		t.Fatalf("Create Put error = %v", err)
	}
	hs.failPut = false

	id := mustCreate(t, env, "sale.order", Attrs{})
	hs.failPut = true
	if err := env.Write("sale.order", []int{id}, Attrs{"partner_id": 1}); err == nil ||
		!strings.Contains(err.Error(), "put failed") {
		t.Fatalf("Write Put error = %v", err)
	}
	hs.failPut = false

	hs.failDelete = true
	if err := env.Unlink("sale.order", []int{id}); err == nil ||
		!strings.Contains(err.Error(), "delete failed") {
		t.Fatalf("Unlink Delete error = %v", err)
	}
	hs.failDelete = false

	hs.failSeq = true
	if n := env.NextSeq("orders"); n != 0 {
		t.Fatalf("NextSeq on failing store = %d, want 0", n)
	}
	hs.failSeq = false
	if env.NextSeq("orders") != 1 || env.NextSeq("orders") != 2 {
		t.Fatal("NextSeq must increment from 1")
	}

	// NewEnvironmentWithStore must use the supplied store, not a fresh one.
	if len(base.All("sale.order")) != 1 {
		t.Fatalf("backing store not used: %v", base.All("sale.order"))
	}
}

func TestFlushComputeFailureModes(t *testing.T) {
	mod := &Module{Name: "cfail", Models: []ModelDef{
		{
			Name: "c.wrong",
			Fields: []FieldDef{
				{Name: "x", Type: "float", Attrs: Attrs{"compute": "_bad", "store": true}},
			},
			Methods: map[string]Method{
				"_bad": func(c *Call, _ ...any) (any, error) { return "not a map", nil },
			},
		},
		{
			Name: "c.err",
			Fields: []FieldDef{
				{Name: "x", Type: "float", Attrs: Attrs{"compute": "_err", "store": true}},
			},
			Methods: map[string]Method{
				"_err": func(c *Call, _ ...any) (any, error) {
					return nil, NewUserError("compute exploded")
				},
			},
		},
		{
			Name: "c.missing",
			Fields: []FieldDef{
				{Name: "x", Type: "float", Attrs: Attrs{"compute": "_nope", "store": true}},
			},
		},
	}}
	reg, err := LoadRegistry(map[string]*Module{"cfail": mod}, []string{"cfail"})
	if err != nil {
		t.Fatal(err)
	}

	env := NewEnvironment(reg)
	if _, err := env.Create("c.wrong", Attrs{}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err == nil || !strings.Contains(err.Error(), "must return map[int]any") {
		t.Fatalf("wrong compute return err = %v", err)
	}

	env2 := NewEnvironment(reg)
	if _, err := env2.Create("c.err", Attrs{}); err != nil {
		t.Fatal(err)
	}
	if err := env2.Flush(); err == nil || !strings.Contains(err.Error(), "compute exploded") {
		t.Fatalf("compute error not propagated: %v", err)
	}

	env3 := NewEnvironment(reg)
	if _, err := env3.Create("c.missing", Attrs{}); err != nil {
		t.Fatal(err)
	}
	if err := env3.Flush(); err == nil || !strings.Contains(err.Error(), "has no method") {
		t.Fatalf("missing compute method err = %v", err)
	}
}

func TestFlushDoesNotConverge(t *testing.T) {
	var tick int
	mod := &Module{Name: "diverge", Models: []ModelDef{{
		Name: "d.model",
		Fields: []FieldDef{
			{Name: "x", Type: "integer", Attrs: Attrs{
				"compute": "_tick", "store": true, "depends": []string{"x"},
			}},
		},
		Methods: map[string]Method{
			"_tick": func(c *Call, _ ...any) (any, error) {
				out := map[int]any{}
				for _, id := range c.IDs {
					tick++
					out[id] = tick
				}
				return out, nil
			},
		},
	}}}
	reg, err := LoadRegistry(map[string]*Module{"diverge": mod}, []string{"diverge"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	if _, err := env.Create("d.model", Attrs{}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err == nil || !strings.Contains(err.Error(), "did not converge") {
		t.Fatalf("diverging compute err = %v", err)
	}
}

func TestAuditFieldsUIDAndIntrospection(t *testing.T) {
	mod := &Module{Name: "aud", Models: []ModelDef{
		{Name: "aud.rec", Fields: []FieldDef{{Name: "name", Type: "char"}}},
	}}
	reg, err := LoadRegistry(map[string]*Module{"aud": mod}, []string{"aud"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	env.UID = 7
	id, err := env.Create("aud.rec", Attrs{"name": "A"})
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := env.Store.Get("aud.rec", id)
	if rec["create_uid"] != 7 || rec["write_uid"] != 7 {
		t.Fatalf("audit uids = %v / %v", rec["create_uid"], rec["write_uid"])
	}
	if _, ok := rec["create_date"].(string); !ok {
		t.Fatalf("create_date = %#v", rec["create_date"])
	}
	if _, ok := rec["write_date"].(string); !ok {
		t.Fatalf("write_date = %#v", rec["write_date"])
	}

	env.UID = 9
	if err := env.Write("aud.rec", []int{id}, Attrs{"name": "B"}); err != nil {
		t.Fatal(err)
	}
	rec, _ = env.Store.Get("aud.rec", id)
	if rec["write_uid"] != 9 || rec["create_uid"] != 7 {
		t.Fatalf("after write uids = create %v write %v", rec["create_uid"], rec["write_uid"])
	}
	if env.Read("aud.rec", 999, "name") != nil {
		t.Fatal("Read missing record must be nil")
	}

	// Explicit audit values on create are preserved.
	id2, err := env.Create("aud.rec", Attrs{"create_uid": 55, "create_date": "2020-01-01 00:00:00"})
	if err != nil {
		t.Fatal(err)
	}
	rec2, _ := env.Store.Get("aud.rec", id2)
	if rec2["create_uid"] != 55 || rec2["create_date"] != "2020-01-01 00:00:00" {
		t.Fatalf("explicit audit values overwritten: %v", rec2)
	}

	// Introspection returns defensive copies.
	order := reg.Models["aud.rec"].FieldOrder()
	order[0] = "mutated"
	if reg.Models["aud.rec"].FieldOrder()[0] == "mutated" {
		t.Fatal("FieldOrder must return a copy")
	}
	if len(reg.Models["aud.rec"].Constraints()) != 0 {
		t.Fatal("unexpected constraints")
	}

	// RankedFields orders by rank and filters by model prefix.
	ereg := mustLoad(t, "sale")
	ranked := ereg.RankedFields("sale.order")
	if len(ranked) == 0 {
		t.Fatal("RankedFields(sale.order) empty")
	}
	seen := map[string]int{}
	for _, e := range ranked {
		if !strings.HasPrefix(e.Model, "sale.order") {
			t.Fatalf("prefix filter leaked %s.%s", e.Model, e.Field)
		}
		seen[e.Model+"."+e.Field] = e.Rank
	}
	if seen["sale.order.line.subtotal"] != 0 || seen["sale.order.amount_total"] != 1 {
		t.Fatalf("ranks = %v", seen)
	}
	if got := ereg.RankedFields(""); len(got) < len(ranked) {
		t.Fatalf("unprefixed RankedFields = %d entries, want >= %d", len(got), len(ranked))
	}

	// Invoke errors.
	if _, err := env.Invoke("no.such", nil, "x"); err == nil {
		t.Fatal("Invoke unknown model must error")
	}
	if _, err := env.Invoke("aud.rec", []int{id}, "nope"); err == nil {
		t.Fatal("Invoke unknown method must error")
	}
	// A layer calling InvokeSuper at depth 0 reports no super implementation.
	base := &Module{Name: "supererr", Models: []ModelDef{{
		Name: "s.x",
		Methods: map[string]Method{"m": func(c *Call, _ ...any) (any, error) {
			return c.InvokeSuper()
		}},
	}}}
	sreg, err := LoadRegistry(map[string]*Module{"supererr": base}, []string{"supererr"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewEnvironment(sreg).Invoke("s.x", nil, "m"); err == nil ||
		!strings.Contains(err.Error(), "no super implementation") {
		t.Fatalf("InvokeSuper at base = %v", err)
	}
}

func TestMemoryStoreSemantics(t *testing.T) {
	s := NewMemoryStore()
	if err := s.Put("m", 1, Attrs{"a": 1, "b": 2}); err != nil {
		t.Fatal(err)
	}
	got, ok := s.Get("m", 1)
	if !ok || got["a"] != 1 || got["b"] != 2 {
		t.Fatalf("Get = %v %v", got, ok)
	}
	got["a"] = 999
	again, _ := s.Get("m", 1)
	if again["a"] != 1 {
		t.Fatalf("Get must return a copy, got %v", again)
	}
	all := s.All("m")
	all[1]["b"] = 999
	again, _ = s.Get("m", 1)
	if again["b"] != 2 {
		t.Fatalf("All must return copies, got %v", again)
	}
	if err := s.Put("m", 1, Attrs{"a": 3}); err != nil {
		t.Fatal(err)
	}
	replaced, _ := s.Get("m", 1)
	if _, still := replaced["b"]; still || replaced["a"] != 3 {
		t.Fatalf("Put must replace whole record: %v", replaced)
	}

	for _, id := range []int{5, 2, 9} {
		_ = s.Put("n", id, Attrs{"kind": "x"})
	}
	if ids := s.Search("n", "kind", "x"); !reflect.DeepEqual(ids, []int{2, 5, 9}) {
		t.Fatalf("Search = %v, want ascending [2 5 9]", ids)
	}
	if ids := s.Search("n", "kind", "y"); len(ids) != 0 {
		t.Fatalf("Search miss = %v", ids)
	}

	id1, _ := s.NextID("m")
	id2, _ := s.NextID("m")
	if id1 != 1001 || id2 != 1002 {
		t.Fatalf("NextID = %d, %d", id1, id2)
	}
	if other, _ := s.NextID("other"); other != 1001 {
		t.Fatalf("NextID per model = %d, want 1001", other)
	}
	if n, _ := s.NextSeq("code"); n != 1 {
		t.Fatalf("NextSeq = %d, want 1", n)
	}
	if err := s.Delete("n", 5); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("n", 5); ok {
		t.Fatal("Delete left record behind")
	}
	_ = s.Delete("n", 12345) // deleting a missing record is a no-op
}

func TestClockFormat(t *testing.T) {
	if _, err := time.Parse("2006-01-02 15:04:05", Clock()); err != nil {
		t.Fatalf("Clock() = %q: %v", Clock(), err)
	}
}

func TestRegistryErrorPathsAndOrdering(t *testing.T) {
	// Unknown mixin target.
	mix := &Module{Name: "mixbad", Models: []ModelDef{{Name: "m.bad", Inherit: []string{"no.parent"}}}}
	if _, err := LoadRegistry(map[string]*Module{"mixbad": mix}, []string{"mixbad"}); err == nil ||
		!strings.Contains(err.Error(), "inherits unknown model") {
		t.Fatalf("unknown mixin err = %v", err)
	}

	// Dependency path through a non-relational field.
	trav := &Module{Name: "trav", Models: []ModelDef{{
		Name: "t.bad",
		Fields: []FieldDef{
			{Name: "name", Type: "char"},
			{Name: "calc", Type: "float", Attrs: Attrs{
				"compute": "_c", "depends": []string{"name.x"},
			}},
		},
	}}}
	if _, err := LoadRegistry(map[string]*Module{"trav": trav}, []string{"trav"}); err == nil ||
		!strings.Contains(err.Error(), "no comodel to traverse") {
		t.Fatalf("bad depends traversal err = %v", err)
	}

	// Missing dependency of an installed module.
	a := &Module{Name: "a", Depends: []string{"ghost"}}
	if _, err := LoadRegistry(map[string]*Module{"a": a}, []string{"a"}); err == nil ||
		!strings.Contains(err.Error(), "unknown module") {
		t.Fatalf("missing dependency err = %v", err)
	}

	// Dependency order is deterministic regardless of install listing order.
	leaf := &Module{Name: "leaf"}
	mid := &Module{Name: "mid", Depends: []string{"leaf"}}
	top := &Module{Name: "top", Depends: []string{"mid"}}
	reg, err := LoadRegistry(map[string]*Module{"leaf": leaf, "mid": mid, "top": top},
		[]string{"top", "leaf", "mid"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reg.Loaded, []string{"leaf", "mid", "top"}) {
		t.Fatalf("Loaded order = %v", reg.Loaded)
	}
	if d := reg.Dump("no.such"); !strings.Contains(d, "unknown model") {
		t.Fatalf("Dump unknown = %q", d)
	}
	// Print helpers must not panic on valid input.
	_ = fmt.Sprint(reg.Dump("leaf"))
}
