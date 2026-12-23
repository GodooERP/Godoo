package orm

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFieldBuildersAllTypes(t *testing.T) {
	cases := []struct {
		name string
		got  FieldBuilder
		typ  string
		attr string
		val  any
	}{
		{"LongTextBuilder", LongTextBuilder("body"), "text", "", nil},
		{"Bool", Bool("flag"), "boolean", "", nil},
		{"Day", Day("date"), "date", "", nil},
		{"Time", Time("at"), "datetime", "", nil},
		{"Pick", Pick("kind", "a", "b"), "selection", "selection", []string{"a", "b"}},
		{"Ref", Ref("parent_id", "p"), "many2one", "comodel", "p"},
		{"Many", Many("lines", "l", "parent_id"), "one2many", "inverse", "parent_id"},
		{"Many2Many", Many2Many("tags", "t"), "many2many", "comodel", "t"},
		{"Binary", Binary("data"), "binary", "", nil},
		{"Image", Image("photo"), "image", "", nil},
		{"Monetary", Monetary("price"), "monetary", "", nil},
		{"Str", Str("name"), "char", "", nil},
		{"Number", Number("qty"), "float", "", nil},
		{"Whole", Whole("count"), "integer", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got.def.Type != tc.typ {
				t.Fatalf("type = %q, want %q", tc.got.def.Type, tc.typ)
			}
			if tc.attr != "" && !reflect.DeepEqual(tc.got.def.Attrs[tc.attr], tc.val) {
				t.Fatalf("%s = %#v, want %#v", tc.attr, tc.got.def.Attrs[tc.attr], tc.val)
			}
		})
	}

	fb := Str("code").Required().Tracked().Default("X").Attrs("index", true, "size", 12)
	if fb.def.Attrs["required"] != true || fb.def.Attrs["tracking"] != true ||
		fb.def.Attrs["default"] != "X" || fb.def.Attrs["index"] != true || fb.def.Attrs["size"] != 12 {
		t.Fatalf("field builder attributes = %#v", fb.def.Attrs)
	}

	var computed FieldBuilder
	computed = Number("total").Attrs("currency_field", "currency_id").
		Computed(func(r Rec) any { return 42.0 }, "qty")
	if computed.def.Attrs["compute"] != "_compute_total" ||
		computed.def.Attrs["currency_field"] != "currency_id" ||
		computed.compute == nil {
		t.Fatalf("computed builder = %#v compute=%v", computed.def, computed.compute != nil)
	}
	mod := Addon("fbtest", nil,
		Define("fb.model").Fields(Str("name"), Number("qty"), computed),
	)
	reg, err := LoadRegistry(map[string]*Module{"fbtest": mod}, []string{"fbtest"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Models["fb.model"].methods["_compute_total"]; !ok {
		t.Fatal("Computed must register its _compute_<field> method")
	}
}

func TestVerboseFieldConstructors(t *testing.T) {
	checks := []struct {
		fd  FieldDef
		typ string
	}{
		{Float("f", nil), "float"},
		{Integer("i", nil), "integer"},
		{LongText("t", nil), "text"},
		{Boolean("b", nil), "boolean"},
		{Date("d", nil), "date"},
		{Datetime("dt", nil), "datetime"},
	}
	for _, c := range checks {
		if c.fd.Type != c.typ {
			t.Fatalf("%s type = %q, want %q", c.fd.Name, c.fd.Type, c.typ)
		}
	}
	if a := With(Attrs{"a": 1}, "b", 2, "odd"); a["a"] != 1 || a["b"] != 2 || len(a) != 2 {
		t.Fatalf("With = %#v", a)
	}
}

func TestBuilderExtendMixinBeforeAfterAndActions(t *testing.T) {
	var log []string
	base := &Module{Name: "bbase", Models: []ModelDef{{
		Name: "doc",
		Fields: []FieldDef{
			{Name: "name", Type: "char"},
			{Name: "state", Type: "char", Attrs: Attrs{"default": "draft"}},
			{Name: "qty", Type: "integer"},
		},
		Methods: map[string]Method{
			"describe": func(c *Call, _ ...any) (any, error) { return "base", nil },
		},
	}}}
	extBefore := Addon("bbefore", []string{"bbase"},
		Extend("doc").Before("describe", func(r Rec) error {
			log = append(log, "before")
			return nil
		}),
	)
	extAfter := Addon("bafter", []string{"bbefore"},
		Extend("doc").After("describe", func(r Rec) error {
			log = append(log, "after")
			return nil
		}),
	)
	reg, err := LoadRegistry(map[string]*Module{
		"bbase": base, "bbefore": extBefore, "bafter": extAfter,
	}, []string{"bafter"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	id := mustCreate(t, env, "doc", Attrs{"name": "D1"})
	out, err := env.Invoke("doc", []int{id}, "describe")
	if err != nil || out != "base" {
		t.Fatalf("describe = %v, %v", out, err)
	}
	if !reflect.DeepEqual(log, []string{"before", "after"}) {
		t.Fatalf("before/after order = %v", log)
	}

	// Extend with Mixin copies fields and methods underneath the model.
	mixMod := Addon("bmix", nil,
		Define("m.base").Fields(Str("name"), Str("shared")).Action("touch", func(r Rec) error {
			return r.Set(Attrs{"name": "touched"})
		}),
		Define("m.child").Mixin("m.base").Fields(Str("shared")),
	)
	mixReg, err := LoadRegistry(map[string]*Module{"bmix": mixMod}, []string{"bmix"})
	if err != nil {
		t.Fatal(err)
	}
	child := mixReg.Models["m.child"]
	if child.Fields["name"] == nil || child.Fields["shared"] == nil {
		t.Fatalf("Mixin fields missing: %v", child.FieldOrder())
	}
	if !reflect.DeepEqual(child.MethodChain("touch"), []string{"bmix"}) {
		t.Fatalf("Mixin method chain = %v", child.MethodChain("touch"))
	}
	mixEnv := NewEnvironment(mixReg)
	cid := mustCreate(t, mixEnv, "m.child", Attrs{"name": "x"})
	if _, err := mixEnv.Invoke("m.child", []int{cid}, "touch"); err != nil {
		t.Fatal(err)
	}
	if got := mixEnv.Read("m.child", cid, "name"); got != "touched" {
		t.Fatalf("mixin method write = %v", got)
	}

	// Action stops at the first failing record.
	failMod := Addon("bfail", nil,
		Define("f.doc").Fields(Whole("seen").Default(0)).Action("touch", func(r Rec) error {
			return r.Set(Attrs{"seen": r.Int("seen") + 1})
		}),
	)
	// Wrap with an action that fails on the second id to assert early exit.
	failMod.Models[0].Methods["boom"] = func(c *Call, _ ...any) (any, error) {
		return true, applyToRecords(c, func(r Rec) error {
			if r.ID == c.IDs[len(c.IDs)-1] {
				return NewUserError("boom on %d", r.ID)
			}
			return r.Set(Attrs{"seen": 99})
		})
	}
	failReg, err := LoadRegistry(map[string]*Module{"bfail": failMod}, []string{"bfail"})
	if err != nil {
		t.Fatal(err)
	}
	failEnv := NewEnvironment(failReg)
	f1 := mustCreate(t, failEnv, "f.doc", Attrs{})
	f2 := mustCreate(t, failEnv, "f.doc", Attrs{})
	if _, err := failEnv.Invoke("f.doc", []int{f1, f2}, "boom"); err == nil {
		t.Fatal("action must return the callback error")
	}
	if failEnv.Read("f.doc", f1, "seen") != 99 || failEnv.Read("f.doc", f2, "seen") != 0 {
		t.Fatalf("action must stop at first error: %v %v",
			failEnv.Read("f.doc", f1, "seen"), failEnv.Read("f.doc", f2, "seen"))
	}
}

func TestBuilderTransitionAndCheckDefault(t *testing.T) {
	mod := Addon("bt", nil,
		Define("bt.rec").Fields(
			Str("name"),
			Pick("state", "a", "b").Default("a"),
		).Transition("to_b", "b", "a").
			Check(func(r Rec) error {
				if r.Str("name") == "bad" {
					return NewUserError("bad name")
				}
				return nil
			}, "name").
			Check(func(r Rec) error { return nil }, "state"),
	)
	reg, err := LoadRegistry(map[string]*Module{"bt": mod}, []string{"bt"})
	if err != nil {
		t.Fatal(err)
	}
	model := reg.Models["bt.rec"]
	if n := len(model.Constraints()); n != 2 {
		t.Fatalf("Constraints = %d, want 2", n)
	}
	env := NewEnvironment(reg)
	id := mustCreate(t, env, "bt.rec", Attrs{})
	if _, err := env.Invoke("bt.rec", []int{id}, "to_b"); err != nil {
		t.Fatal(err)
	}
	mustFlush(t, env)
	if got := env.Read("bt.rec", id, "state"); got != "b" {
		t.Fatalf("state = %v, want b", got)
	}
	// Second transition is rejected because state is no longer "a".
	if _, err := env.Invoke("bt.rec", []int{id}, "to_b"); err == nil ||
		!strings.Contains(err.Error(), "cannot move from") {
		t.Fatalf("transition error = %v", err)
	}
	// Label fallback is used when name is empty.
	id2 := mustCreate(t, env, "bt.rec", Attrs{})
	mustFlush(t, env)
	if _, err := env.Invoke("bt.rec", []int{id2}, "to_b"); err != nil {
		t.Fatal(err)
	}
}

func TestRecHelpers(t *testing.T) {
	mod := Addon("recmod", nil,
		Define("rec.doc").Fields(
			Str("name"),
			Number("qty").Default(1.5),
			Whole("count").Default(2),
			Bool("active").Default(true),
			Ref("parent_id", "rec.doc"),
			Many("child_ids", "rec.doc", "parent_id"),
		),
		Define("rec.line").Fields(
			Number("amount").Default(3.0),
			Ref("doc_id", "rec.doc"),
		),
	)
	reg, err := LoadRegistry(map[string]*Module{"recmod": mod}, []string{"recmod"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	parent := mustCreate(t, env, "rec.doc", Attrs{"name": "Parent"})
	child := mustCreate(t, env, "rec.doc", Attrs{"parent_id": parent})
	mustFlush(t, env)
	for i := 0; i < 2; i++ {
		mustCreate(t, env, "rec.line", Attrs{"doc_id": parent})
	}
	mustFlush(t, env)

	r := Rec{Env: env, Model: "rec.doc", ID: parent}
	if r.Str("name") != "Parent" || r.Num("qty") != 1.5 || r.Int("count") != 2 || !r.Bool("active") {
		t.Fatalf("Rec readers wrong: %q %v %d %v", r.Str("name"), r.Num("qty"), r.Int("count"), r.Bool("active"))
	}
	if r.Int("name") != 0 || r.Num("nope") != 0 || r.Bool("nope") {
		t.Fatal("non-numeric/missing reads must be zero values")
	}
	if r.Label() != "Parent" {
		t.Fatalf("Label = %q", r.Label())
	}
	unnamed := Rec{Env: env, Model: "rec.doc", ID: 999}
	if unnamed.Label() != "rec.doc#999" {
		t.Fatalf("Label fallback = %q", unnamed.Label())
	}
	lines := r.Rel("child_ids")
	if len(lines) != 1 || lines[0].ID != child {
		t.Fatalf("Rel(child_ids) = %v", lines)
	}
	if r.Rel("nope") != nil {
		t.Fatal("Rel on unknown field must be nil")
	}
	followed := lines[0].Follow("parent_id")
	if followed.Model != "rec.doc" || followed.ID != parent {
		t.Fatalf("Follow = %+v", followed)
	}
	if empty := r.Follow("nope"); empty.ID != 0 {
		t.Fatalf("Follow unknown = %+v", empty)
	}
	if c := CountIf(lines, func(x Rec) bool { return x.ID == child }); c != 1 {
		t.Fatalf("CountIf = %d", c)
	}
	if s := Sum(lines, "qty"); s != 1.5 {
		t.Fatalf("Sum = %v", s)
	}
	if err := r.Set(Attrs{"name": "Renamed"}); err != nil {
		t.Fatal(err)
	}
	if r.Str("name") != "Renamed" {
		t.Fatalf("Set did not update record: %q", r.Str("name"))
	}
}

func TestDiscoverModulesErrorPathsAndRoots(t *testing.T) {
	writeManifest := func(root, dir, content string) {
		t.Helper()
		p := filepath.Join(root, dir)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "manifest.json"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Malformed JSON is reported with the manifest path.
	root := t.TempDir()
	writeManifest(root, "badjson", `{`)
	if _, _, err := DiscoverModules(root); err == nil || !strings.Contains(err.Error(), "parse") {
		t.Fatalf("bad JSON err = %v", err)
	}

	// Manifest without name/modules is invalid.
	root = t.TempDir()
	writeManifest(root, "invalid", `{"name":"","modules":[]}`)
	if _, _, err := DiscoverModules(root); err == nil || !strings.Contains(err.Error(), "invalid manifest") {
		t.Fatalf("invalid manifest err = %v", err)
	}

	// Unregistered module name is an error.
	root = t.TempDir()
	writeManifest(root, "unreg", `{"name":"unreg","modules":["never_registered_module"]}`)
	if _, _, err := DiscoverModules(root); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("unregistered err = %v", err)
	}

	// Missing root directory propagates the scan error.
	if _, _, err := DiscoverModules(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing root must error")
	}

	// RegisterModule rejects a nil factory.
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("RegisterModule(nil) must panic")
			}
		}()
		RegisterModule("nilmod", nil)
	}()

	// Two roots merge, with non-directory entries skipped.
	rootA, rootB := t.TempDir(), t.TempDir()
	RegisterModule("rootmod_a", func() *Module { return &Module{Name: "rootmod_a"} })
	RegisterModule("rootmod_b", func() *Module { return &Module{Name: "rootmod_b"} })
	writeManifest(rootA, "a", `{"name":"a","modules":["rootmod_a"]}`)
	writeManifest(rootB, "b", `{"name":"b","modules":["rootmod_b"]}`)
	if err := os.WriteFile(filepath.Join(rootA, "afile.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	found, manifests, err := DiscoverModulesFromRoots([]string{rootA, rootB})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found["rootmod_a"] == nil || found["rootmod_b"] == nil {
		t.Fatalf("discovered roots = %v", found)
	}
	if len(manifests) != 2 {
		t.Fatalf("manifests = %v", manifests)
	}

	// A module discovered under two roots is rejected.
	rootC := t.TempDir()
	writeManifest(rootC, "dup", `{"name":"dup","modules":["rootmod_a"]}`)
	if _, _, err := DiscoverModulesFromRoots([]string{rootA, rootC}); err == nil ||
		!strings.Contains(err.Error(), "discovered twice") {
		t.Fatalf("duplicate root err = %v", err)
	}
}
