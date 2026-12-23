package webroutes

import (
	"regexp"
	"testing"

	"godoo/internal/orm"
)

func TestXMLIDSeedAndEnsure(t *testing.T) {
	_, newEnv := testServer(t) // runs SeedAdmin
	env := newEnv()

	// SeedAdmin registered the framework xmlids (Python base data names).
	model, id, ok := env.XMLIDLookup("base.user_admin")
	if !ok || model != "res.users" {
		t.Fatalf("base.user_admin lookup = %q,%d,%v", model, id, ok)
	}
	if got := env.Read("res.users", id, "login"); got != "admin" {
		t.Fatalf("base.user_admin login = %v", got)
	}
	cmodel, cid, ok := env.XMLIDLookup("base.main_company")
	if !ok || cmodel != "res.company" {
		t.Fatalf("base.main_company lookup = %q,%d,%v", cmodel, cid, ok)
	}

	// EnsureXMLID prefers the registered base.main_company.
	if xid, ok := env.EnsureXMLID("res.company", cid); !ok || xid != "base.main_company" {
		t.Fatalf("EnsureXMLID(company) = %q,%v, want base.main_company", xid, ok)
	}

	// A record without any xmlid gets a synthetic __export__ one,
	// persisted and stable across calls.
	uid, err := env.Create("res.users", orm.Attrs{"login": "bob", "name": "Bob"})
	if err != nil {
		t.Fatal(err)
	}
	xid, ok := env.EnsureXMLID("res.users", uid)
	if !ok || !regexp.MustCompile(`^__export__\.res_users_\d+_[0-9a-f]{8}$`).MatchString(xid) {
		t.Fatalf("EnsureXMLID(new user) = %q,%v", xid, ok)
	}
	xid2, _ := env.EnsureXMLID("res.users", uid)
	if xid2 != xid {
		t.Fatalf("EnsureXMLID not stable: %q vs %q", xid, xid2)
	}
	if m, rid, ok := env.XMLIDLookup(xid); !ok || m != "res.users" || rid != uid {
		t.Fatalf("lookup synthetic = %q,%d,%v", m, rid, ok)
	}
	// Exactly one synthetic row for the record.
	n := 0
	for _, xidRow := range env.Store.Search("ir.model.data", "model", "res.users") {
		rec, ok := env.Store.Get("ir.model.data", xidRow)
		if !ok {
			continue
		}
		if v, _ := orm.ToInt(rec["res_id"]); v == uid {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("synthetic xmlid rows for new user = %d, want 1", n)
	}

	// RegisterXMLID upserts by (module, name): re-registering reassigns.
	other, err := env.Create("res.users", orm.Attrs{"login": "carol", "name": "Carol"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.RegisterXMLID("demo", "someone", "res.users", uid); err != nil {
		t.Fatal(err)
	}
	if err := env.RegisterXMLID("demo", "someone", "res.users", other); err != nil {
		t.Fatal(err)
	}
	if _, rid, ok := env.XMLIDLookup("demo.someone"); !ok || rid != other {
		t.Fatalf("upsert lookup res_id = %d,%v, want %d", rid, ok, other)
	}
}

// TestSeedBaseXMLIDs: SeedAdmin and SeedMetadata bind base.* external IDs
// through ir.model.data, resolve them via Env.Ref, and are idempotent.
func TestSeedBaseXMLIDs(t *testing.T) {
	_, newEnv := testServer(t) // testServer runs SeedAdmin
	env := newEnv()

	userRow, ok := env.LookupXMLID("base.user_admin")
	if !ok || userRow.Model != "res.users" || !userRow.NoUpdate {
		t.Fatalf("base.user_admin = %+v ok=%v", userRow, ok)
	}
	admins := env.Store.Search("res.users", "login", "admin")
	if len(admins) != 1 || userRow.ResID != admins[0] {
		t.Fatalf("admin users = %v, base.user_admin res_id = %d", admins, userRow.ResID)
	}
	companyRow, ok := env.LookupXMLID("base.main_company")
	if !ok || companyRow.Model != "res.company" || !companyRow.NoUpdate {
		t.Fatalf("base.main_company = %+v ok=%v", companyRow, ok)
	}
	user, _ := env.Store.Get("res.users", admins[0])
	if companyID, _ := orm.ToInt(user["company_id"]); companyID != companyRow.ResID {
		t.Fatalf("admin company_id = %d, base.main_company = %d", companyID, companyRow.ResID)
	}
	if model, id, err := env.Ref("base.user_admin"); err != nil || model != "res.users" || id != admins[0] {
		t.Fatalf("Ref(base.user_admin) = %q, %d, %v", model, id, err)
	}

	if err := SeedMetadata(env); err != nil {
		t.Fatal(err)
	}
	before := len(env.Store.All("ir.model.data"))
	if err := SeedMetadata(env); err != nil {
		t.Fatal(err)
	}
	if after := len(env.Store.All("ir.model.data")); after != before {
		t.Fatalf("ir.model.data rows after second SeedMetadata = %d, want %d", after, before)
	}
	for xmlid, model := range map[string]string{
		"base.action_res_users":              "ir.actions.act_window",
		"base.action_ir_module_module":       "ir.actions.act_window",
		"base.menu_settings":                 "ir.ui.menu",
		"base.menu_users":                    "ir.ui.menu",
		"base.menu_apps":                     "ir.ui.menu",
		"base.view_users_list":               "ir.ui.view",
		"base.view_users_form":               "ir.ui.view",
		"base.view_users_preferences_form":   "ir.ui.view",
		"base.view_change_password_own_form": "ir.ui.view",
		"base.view_module_list":              "ir.ui.view",
		"base.view_module_form":              "ir.ui.view",
	} {
		row, ok := env.LookupXMLID(xmlid)
		if !ok || row.Model != model || row.NoUpdate {
			t.Errorf("%s = %+v ok=%v, want %s updatable (noupdate false)", xmlid, row, ok, model)
			continue
		}
		if _, id, err := env.Ref(xmlid); err != nil || id != row.ResID {
			t.Errorf("Ref(%s) = %d, %v; want %d", xmlid, id, err, row.ResID)
		}
	}
}

// TestSeedAdminBackfillsLegacyXMLIDs: a database with the admin user but no
// ir.model.data rows gets base.user_admin / base.main_company on next boot
// without duplicating the user or company.
func TestSeedAdminBackfillsLegacyXMLIDs(t *testing.T) {
	_, newEnv := testServer(t)
	env := newEnv()
	for id := range env.Store.All("ir.model.data") {
		if err := env.Store.Delete("ir.model.data", id); err != nil {
			t.Fatal(err)
		}
	}
	usersBefore := len(env.Store.All("res.users"))
	companiesBefore := len(env.Store.All("res.company"))
	if err := SeedAdmin(env); err != nil {
		t.Fatal(err)
	}
	if _, ok := env.LookupXMLID("base.user_admin"); !ok {
		t.Fatal("base.user_admin not backfilled")
	}
	if _, ok := env.LookupXMLID("base.main_company"); !ok {
		t.Fatal("base.main_company not backfilled")
	}
	if got := len(env.Store.All("res.users")); got != usersBefore {
		t.Fatalf("users after backfill = %d, want %d", got, usersBefore)
	}
	if got := len(env.Store.All("res.company")); got != companiesBefore {
		t.Fatalf("companies after backfill = %d, want %d", got, companiesBefore)
	}
}

// TestLoadMenusExposeXMLID: load_menus carries the menu's external ID.
func TestLoadMenusExposeXMLID(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)
	result, _ := callKW(t, mux, cookie, "ir.ui.menu", "load_menus", `[false]`, "{}")
	menus := result.(map[string]any)
	want := map[string]string{
		"Settings": "base.menu_settings",
		"Users":    "base.menu_users",
		"Apps":     "base.menu_apps",
	}
	for _, v := range menus {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if xmlid, checked := want[name]; checked {
			if m["xmlid"] != xmlid {
				t.Fatalf("menu %s xmlid = %v, want %s", name, m["xmlid"], xmlid)
			}
			delete(want, name)
		}
	}
	if len(want) != 0 {
		t.Fatalf("menus not found: %v", want)
	}
}

// TestSeedMetadataRefreshesCodeOwnedRecords: base actions, menus and views
// are code-owned metadata (noupdate false); stale values are repaired on
// the next boot while records keep the same ids and xmlids.
func TestSeedMetadataRefreshesCodeOwnedRecords(t *testing.T) {
	_, newEnv := testServer(t)
	env := newEnv()
	if err := SeedMetadata(env); err != nil {
		t.Fatal(err)
	}
	viewRow, ok := env.LookupXMLID("base.view_users_list")
	if !ok {
		t.Fatal("base.view_users_list missing")
	}
	if err := env.Write("ir.ui.view", []int{viewRow.ResID}, orm.Attrs{
		"arch_base": "<list><field name=\"name\"/></list>", "priority": 99,
	}); err != nil {
		t.Fatal(err)
	}
	menuRow, ok := env.LookupXMLID("base.menu_apps")
	if !ok {
		t.Fatal("base.menu_apps missing")
	}
	if err := env.Write("ir.ui.menu", []int{menuRow.ResID}, orm.Attrs{
		"name": "Stale Apps", "sequence": 999,
	}); err != nil {
		t.Fatal(err)
	}

	if err := SeedMetadata(env); err != nil {
		t.Fatal(err)
	}
	view, _ := env.Store.Get("ir.ui.view", viewRow.ResID)
	if arch, _ := view["arch_base"].(string); arch == "<list><field name=\"name\"/></list>" || arch == "" {
		t.Fatalf("base view arch not refreshed: %q", arch)
	}
	if got, _ := orm.ToInt(view["priority"]); got != 16 {
		t.Fatalf("base view priority = %v, want 16", view["priority"])
	}
	menu, _ := env.Store.Get("ir.ui.menu", menuRow.ResID)
	if name, _ := menu["name"].(string); name != "Apps" {
		t.Fatalf("base menu name = %q, want Apps", name)
	}
	if seq, _ := orm.ToInt(menu["sequence"]); seq != 20 {
		t.Fatalf("base menu sequence = %v, want 20", menu["sequence"])
	}
	if got := len(env.Store.All("ir.ui.view")); got == 0 {
		t.Fatal("views disappeared")
	}
}
