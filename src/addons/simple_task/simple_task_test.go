package simpletask

import (
	"fmt"
	"testing"

	"godoo/internal/addons/base"
	"godoo/internal/orm"
)

func testEnv(t *testing.T) *orm.Env {
	t.Helper()
	reg, err := orm.LoadRegistry(map[string]*orm.Module{
		"base": base.Module(), "simple_task": Module(),
	}, []string{"base", "simple_task"})
	if err != nil {
		t.Fatal(err)
	}
	return orm.NewEnvironment(reg)
}

func TestComputes(t *testing.T) {
	env := testEnv(t)
	work, err := env.Create("simple.category", orm.Attrs{"name": "Work"})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := env.Create("simple.category", orm.Attrs{"name": "Development", "parent_id": work})
	if err != nil {
		t.Fatal(err)
	}
	front, err := env.Create("simple.category", orm.Attrs{"name": "Frontend", "parent_id": dev})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("simple.category", front, "complete_name"); got != "Work / Development / Frontend" {
		t.Fatalf("complete_name = %v", got)
	}

	proj, err := env.Create("simple.project", orm.Attrs{"name": "P1"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := env.Create("simple.task", orm.Attrs{"name": "T1", "project_id": proj})
	if err != nil {
		t.Fatal(err)
	}
	line, err := env.Create("simple.task.line", orm.Attrs{
		"task_id": task, "name": "L1", "qty": 2.0, "price_unit": 150.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("simple.project", proj, "task_count"); got != 1 {
		t.Fatalf("task_count = %v, want 1", got)
	}
	if got := env.Read("simple.task.line", line, "subtotal"); got != 300.0 {
		t.Fatalf("subtotal = %v, want 300", got)
	}
	if got := env.Read("simple.task", task, "priority"); got != "normal" {
		t.Fatalf("priority default = %v, want normal", got)
	}
}

func TestSeedIdempotent(t *testing.T) {
	env := testEnv(t)
	// Demo refs point at base.user_admin (seeded by the server as login admin
	// and bound in ir.model.data).
	adminID, err := env.Create("res.users", orm.Attrs{"login": "admin", "name": "Administrator"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("base", "user_admin", "res.users", adminID, true); err != nil {
		t.Fatal(err)
	}
	counts := func() map[string]int {
		out := map[string]int{}
		for _, model := range []string{
			"ir.ui.view", "ir.actions.act_window", "ir.ui.menu",
			"simple.project", "simple.tag", "simple.category", "simple.task", "simple.task.line",
		} {
			out[model] = len(env.Store.All(model))
		}
		return out
	}
	if err := Seed(env); err != nil {
		t.Fatal(err)
	}
	first := counts()
	want := map[string]int{
		"ir.ui.view": 17, "ir.actions.act_window": 4, "ir.ui.menu": 4,
		"simple.project": 3, "simple.tag": 5, "simple.category": 5,
		"simple.task": 6, "simple.task.line": 2,
	}
	for model, w := range want {
		if first[model] != w {
			t.Fatalf("after seed %s = %d, want %d (all: %v)", model, first[model], w, first)
		}
	}
	if err := Seed(env); err != nil {
		t.Fatal(err)
	}
	second := counts()
	for model, w := range want {
		if second[model] != w {
			t.Fatalf("after second seed %s = %d, want %d (not idempotent)", model, second[model], w)
		}
	}
	// Demo computes landed: task with lines has subtotals, category chain names.
	ids := env.Search("simple.category", "name", "Frontend")
	if len(ids) != 1 || env.Read("simple.category", ids[0], "complete_name") != "Work / Development / Frontend" {
		t.Fatalf("seeded category complete_name wrong: ids=%v", ids)
	}
	lines := env.AllIDs("simple.task.line")
	total := 0.0
	for _, id := range lines {
		total += orm.ToFloat(env.Read("simple.task.line", id, "subtotal"))
	}
	if total != 600.0 {
		t.Fatalf("seeded line subtotals sum = %v, want 600", total)
	}

	// Every seeded record is owned by the module through ir.model.data, and
	// ref= resolved through it (base.user_admin for demo user_id).
	row, ok := env.LookupXMLID("simple_task.simple_task_view_list")
	if !ok || row.Model != "ir.ui.view" || row.ResID == 0 {
		t.Fatalf("simple_task.simple_task_view_list = %+v ok=%v", row, ok)
	}
	taskRow, ok := env.LookupXMLID("simple_task.task_design_landing")
	if !ok || taskRow.Model != "simple.task" {
		t.Fatalf("simple_task.task_design_landing = %+v ok=%v", taskRow, ok)
	}
	if got := env.Read("simple.task", taskRow.ResID, "user_id"); got != adminID {
		t.Fatalf("seeded task user_id = %v, want admin %d", got, adminID)
	}
	model, id, err := env.Ref("simple_task.project_website")
	if err != nil || model != "simple.project" || id == 0 {
		t.Fatalf("Ref(project_website) = %q, %d, %v", model, id, err)
	}
	for _, rec := range env.Store.All("ir.model.data") {
		if rec["module"] == "simple_task" && rec["res_id"] == nil {
			t.Fatalf("xmlid without target: %v", rec)
		}
	}
}

// TestSeedXMLIDRefreshAndNoUpdate covers the ir.model.data reload rules:
// records flagged noupdate (demo data) keep user edits, regular seed data
// (views, actions, menus) is refreshed from XML on each seed.
func TestSeedXMLIDRefreshAndNoUpdate(t *testing.T) {
	env := testEnv(t)
	adminID, err := env.Create("res.users", orm.Attrs{"login": "admin", "name": "Administrator"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("base", "user_admin", "res.users", adminID, true); err != nil {
		t.Fatal(err)
	}
	if err := Seed(env); err != nil {
		t.Fatal(err)
	}
	projectRow, ok := env.LookupXMLID("simple_task.project_website")
	if !ok || !projectRow.NoUpdate {
		t.Fatalf("project_website row = %+v ok=%v, want noupdate demo row", projectRow, ok)
	}
	if err := env.Write("simple.project", []int{projectRow.ResID}, orm.Attrs{"name": "Renamed by user"}); err != nil {
		t.Fatal(err)
	}
	viewRow, ok := env.LookupXMLID("simple_task.simple_task_view_list")
	if !ok || viewRow.NoUpdate {
		t.Fatalf("view row = %+v ok=%v, want updatable view", viewRow, ok)
	}
	if err := env.Write("ir.ui.view", []int{viewRow.ResID}, orm.Attrs{"arch_base": "<list/>"}); err != nil {
		t.Fatal(err)
	}

	if err := Seed(env); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("simple.project", projectRow.ResID, "name"); got != "Renamed by user" {
		t.Fatalf("noupdate project name = %v, want user edit preserved", got)
	}
	rec, _ := env.Store.Get("ir.ui.view", viewRow.ResID)
	if rec["arch_base"] == "<list/>" {
		t.Fatal("regular seed view was not refreshed from XML")
	}
}

// TestSeedAdoptsLegacyNaturalKeyRecord: a record created before ir.model.data
// existed is adopted by the natural-key fallback instead of duplicated.
func TestSeedAdoptsLegacyNaturalKeyRecord(t *testing.T) {
	env := testEnv(t)
	adminID, err := env.Create("res.users", orm.Attrs{"login": "admin", "name": "Administrator"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("base", "user_admin", "res.users", adminID, true); err != nil {
		t.Fatal(err)
	}
	legacyID, err := env.Create("simple.project", orm.Attrs{"name": "Website Relaunch"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Seed(env); err != nil {
		t.Fatal(err)
	}
	row, ok := env.LookupXMLID("simple_task.project_website")
	if !ok || row.ResID != legacyID {
		t.Fatalf("project_website = %+v ok=%v, want adopted legacy %d", row, ok, legacyID)
	}
	if ids := env.Store.Search("simple.project", "name", "Website Relaunch"); len(ids) != 1 {
		t.Fatalf("Website Relaunch projects = %v, want exactly the legacy record", ids)
	}
}

// TestDisableModuleRemovesSeededRecords ties seeding to ir.model.data
// ownership: disabling simple_task at boot removes everything its seed
// created and every simple_task.* identifier.
func TestDisableModuleRemovesSeededRecords(t *testing.T) {
	all := map[string]*orm.Module{"base": base.Module(), "simple_task": Module()}
	reg, err := orm.LoadRegistry(all, []string{"base", "simple_task"})
	if err != nil {
		t.Fatal(err)
	}
	store := orm.NewMemoryStore()
	env := orm.NewEnvironmentWithStore(reg, store)
	en, err := orm.ResolveEnablement(env, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(en.Active) != 2 {
		t.Fatalf("Active = %v, want base+simple_task", en.Active)
	}
	env = orm.NewEnvironmentWithStore(reg, store)
	adminID, err := env.Create("res.users", orm.Attrs{"login": "admin", "name": "Administrator"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("base", "user_admin", "res.users", adminID, true); err != nil {
		t.Fatal(err)
	}
	if err := Seed(env); err != nil {
		t.Fatal(err)
	}
	if len(env.Store.All("simple.task")) == 0 || len(env.Store.All("ir.ui.view")) == 0 {
		t.Fatal("seed produced no records to remove")
	}

	ids := env.Store.Search("ir.module.module", "name", "simple_task")
	if len(ids) != 1 {
		t.Fatalf("simple_task module rows = %v", ids)
	}
	if err := env.Write("ir.module.module", []int{ids[0]}, orm.Attrs{"state": orm.ModuleToRemove}); err != nil {
		t.Fatal(err)
	}

	bootReg, err := orm.LoadRegistry(all, []string{"base"})
	if err != nil {
		t.Fatal(err)
	}
	boot := orm.NewEnvironmentWithStore(bootReg, store)
	en, err = orm.ResolveEnablement(boot, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"simple_task"}; len(en.Removed) != 1 || en.Removed[0] != want[0] {
		t.Fatalf("Removed = %v, want %v", en.Removed, want)
	}
	for _, model := range []string{"simple.task", "simple.task.line", "simple.project", "simple.tag", "simple.category", "ir.ui.view", "ir.actions.act_window", "ir.ui.menu"} {
		if left := len(store.All(model)); left != 0 {
			t.Fatalf("%s still has %d records after disabling simple_task", model, left)
		}
	}
	for _, rec := range store.All("ir.model.data") {
		if rec["module"] == "simple_task" {
			t.Fatalf("simple_task xmlid survived module removal: %v", rec)
		}
	}
}

// TestSeedOwnsOne2ManyChildren: children created by one2many eval commands
// get deterministic simple_task xmlids derived from the parent record id so
// module uninstall removes them with the parent, and a later seed does not
// duplicate them.
func TestSeedOwnsOne2ManyChildren(t *testing.T) {
	env := seededEnv(t)
	lines := env.Store.All("simple.task.line")
	if len(lines) != 2 {
		t.Fatalf("seeded task lines = %d, want 2", len(lines))
	}
	for i := 0; i < 2; i++ {
		xmlid := fmt.Sprintf("simple_task.task_design_landing_line_ids_%d", i)
		row, ok := env.LookupXMLID(xmlid)
		if !ok || row.Model != "simple.task.line" || row.ResID == 0 {
			t.Fatalf("%s = %+v ok=%v", xmlid, row, ok)
		}
		if _, exists := lines[row.ResID]; !exists {
			t.Fatalf("%s points at missing line %d", xmlid, row.ResID)
		}
	}
	if err := Seed(env); err != nil {
		t.Fatal(err)
	}
	if got := len(env.Store.All("simple.task.line")); got != 2 {
		t.Fatalf("task lines after reseed = %d, want 2 (no duplicates)", got)
	}
}

// TestSeedAdoptsLegacyOne2ManyChildren: children created by a seed before
// child ownership existed have no xmlids; the next seed adopts them in id
// order and binds their derived xmlids without touching their values.
func TestSeedAdoptsLegacyOne2ManyChildren(t *testing.T) {
	env := seededEnv(t)
	for id, rec := range env.Store.All("ir.model.data") {
		if rec["model"] == "simple.task.line" {
			if err := env.Store.Delete("ir.model.data", id); err != nil {
				t.Fatal(err)
			}
		}
	}
	before := env.Store.All("simple.task.line")
	if err := Seed(env); err != nil {
		t.Fatal(err)
	}
	after := env.Store.All("simple.task.line")
	if len(after) != len(before) {
		t.Fatalf("task lines after adoption = %d, want %d", len(after), len(before))
	}
	for i := 0; i < len(before); i++ {
		xmlid := fmt.Sprintf("simple_task.task_design_landing_line_ids_%d", i)
		row, ok := env.LookupXMLID(xmlid)
		if !ok || row.Model != "simple.task.line" {
			t.Fatalf("%s not adopted: %+v ok=%v", xmlid, row, ok)
		}
		if _, exists := before[row.ResID]; !exists {
			t.Fatalf("%s adopted unexpected line %d", xmlid, row.ResID)
		}
	}
}

func seededEnv(t *testing.T) *orm.Env {
	t.Helper()
	env := testEnv(t)
	adminID, err := env.Create("res.users", orm.Attrs{"login": "admin", "name": "Administrator"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("base", "user_admin", "res.users", adminID, true); err != nil {
		t.Fatal(err)
	}
	if err := Seed(env); err != nil {
		t.Fatal(err)
	}
	return env
}
