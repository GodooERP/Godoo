package webroutes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"godoo/internal/orm"
)

func loginCookie(t *testing.T, mux http.Handler) *http.Cookie {
	t.Helper()
	rec := doReq(mux, "GET", "/web/login", nil, nil)
	csrf := csrfOf(t, rec.Body.String())
	anon := sessionCookie(t, rec)
	rec = doReq(mux, "POST", "/web/login", url.Values{
		"csrf_token": {csrf}, "login": {"admin"}, "password": {"admin"},
	}, []*http.Cookie{anon})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login = %d", rec.Code)
	}
	return sessionCookie(t, rec)
}

func callKW(t *testing.T, mux http.Handler, cookie *http.Cookie, model, method, argsJSON, kwargsJSON string) (any, map[string]any) {
	t.Helper()
	if argsJSON == "" {
		argsJSON = "[]"
	}
	if kwargsJSON == "" {
		kwargsJSON = "{}"
	}
	params := fmt.Sprintf(`{"model":%q,"method":%q,"args":%s,"kwargs":%s}`,
		model, method, argsJSON, kwargsJSON)
	rec := rpc(mux, "/web/dataset/call_kw", "call", params, []*http.Cookie{cookie})
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  map[string]any  `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("call_kw %s.%s: %v (%s)", model, method, err, rec.Body.String())
	}
	if envelope.Error != nil {
		t.Fatalf("call_kw %s.%s error: %s", model, method, rec.Body.String())
	}
	var result any
	_ = json.Unmarshal(envelope.Result, &result)
	return result, envelope.Error
}

func seedAndLogin(t *testing.T) (*Server, http.Handler, *http.Cookie, func() *orm.Env) {
	t.Helper()
	srv, newEnv := testServer(t)
	if err := SeedMetadata(newEnv()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.Register(mux)
	cookie := loginCookie(t, mux)
	return srv, mux, cookie, newEnv
}

// TestCallButtonPreferenceChangePassword covers the form object-button
// endpoint (POST /web/dataset/call_button/<model>/<method>): OWL form
// buttons post there, and a 404/non-JSON response surfaces in the client
// as "Connection lost".
func TestCallButtonPreferenceChangePassword(t *testing.T) {
	_, mux, cookie, newEnv := seedAndLogin(t)
	uid := newEnv().Store.Search("res.users", "login", "admin")[0]

	// OWL shape: model/method in both path and params body.
	rec := rpc(mux, "/web/dataset/call_button/res.users/preference_change_password", "call",
		fmt.Sprintf(`{"model":"res.users","method":"preference_change_password","args":[[%d]],"kwargs":{"context":{}}}`, uid),
		[]*http.Cookie{cookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("call_button status = %d (%s)", rec.Code, rec.Body.String())
	}
	var envelope struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("call_button non-JSON response: %v (%s)", err, rec.Body.String())
	}
	if envelope.Error != nil {
		t.Fatalf("call_button error: %s", rec.Body.String())
	}
	if envelope.Result["res_model"] != "change.password.own" || envelope.Result["target"] != "new" {
		t.Fatalf("call_button result = %v, want change.password.own wizard action", envelope.Result)
	}
	// clean_action must fill views (OWL does action.views.map(...)).
	views, ok := envelope.Result["views"].([]any)
	if !ok || len(views) != 1 {
		t.Fatalf("call_button views = %v, want [[false form]]", envelope.Result["views"])
	}
	if pair, ok := views[0].([]any); !ok || len(pair) != 2 || pair[0] != false || pair[1] != "form" {
		t.Fatalf("call_button views[0] = %v, want [false form]", views[0])
	}

	// Path-only shape: model/method taken from the URL path.
	rec = rpc(mux, "/web/dataset/call_button/res.users/preference_change_password", "call",
		fmt.Sprintf(`{"args":[[%d]],"kwargs":{}}`, uid),
		[]*http.Cookie{cookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("path-only call_button status = %d (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("path-only call_button error: %s", rec.Body.String())
	}
}

// TestWebReadGroupSelection covers grouped loading (kanban/list):
// selection groups expand in declaration order with __count and, when
// auto-unfolded, __records read through the unfold specification.
func TestWebReadGroupSelection(t *testing.T) {
	_, mux, cookie, newEnv := seedAndLogin(t)
	env := newEnv()
	for _, vals := range []orm.Attrs{
		{"title": "B1", "state": "draft"},
		{"title": "B2", "state": "draft"},
		{"title": "B3", "state": "done"},
		{"title": "B4"},
	} {
		if _, err := env.Create("test.book", vals); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}

	result, _ := callKW(t, mux, cookie, "test.book", "web_read_group", "[]",
		`{"domain":[],"groupby":["state"],"aggregates":["__count"],"auto_unfold":true,`+
			`"unfold_read_specification":{"title":{}},"context":{"uid":1}}`)
	top, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("web_read_group result = %T %v", result, result)
	}
	if top["length"] != float64(3) {
		t.Fatalf("length = %v, want 3", top["length"])
	}
	groups, ok := top["groups"].([]any)
	if !ok || len(groups) != 3 {
		t.Fatalf("groups = %v, want 3 groups", top["groups"])
	}
	want := []struct {
		state string
		count float64
	}{
		{"draft", 2}, {"done", 1},
	}
	for i, w := range want {
		g := groups[i].(map[string]any)
		if g["state"] != w.state || g["__count"] != w.count {
			t.Fatalf("groups[%d] = %v, want state=%s count=%v", i, g, w.state, w.count)
		}
		records, ok := g["__records"].([]any)
		if !ok || len(records) != int(w.count) {
			t.Fatalf("groups[%d].__records = %v, want %v records", i, g["__records"], w.count)
		}
	}
	// The unset-state book lands in the trailing false group.
	last := groups[2].(map[string]any)
	if last["state"] != false || last["__count"] != float64(1) {
		t.Fatalf("last group = %v, want false group with count 1", last)
	}
}

// TestFormattedReadGroupingSets covers the pivot endpoint: per-set
// formatted groups with selection expansion, full-spec aggregate keys
// and __extra_domain, plus the numeric aggregator in fields_get.
func TestFormattedReadGroupingSets(t *testing.T) {
	_, mux, cookie, newEnv := seedAndLogin(t)
	env := newEnv()
	author, err := env.Create("test.author", orm.Attrs{"name": "A1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, vals := range []orm.Attrs{
		{"title": "B1", "state": "draft", "pages": 10, "author_id": author},
		{"title": "B2", "state": "draft", "pages": 5},
		{"title": "B3", "state": "done", "pages": 7, "author_id": author},
		{"title": "B4", "pages": 3, "author_id": author},
	} {
		if _, err := env.Create("test.book", vals); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}

	// fields_get advertises the numeric aggregator pivot measures need.
	fg, _ := callKW(t, mux, cookie, "test.book", "fields_get", "[]", "{}")
	pages := fg.(map[string]any)["pages"].(map[string]any)
	if pages["aggregator"] != "sum" {
		t.Fatalf("pages aggregator = %v, want sum", pages["aggregator"])
	}

	result, _ := callKW(t, mux, cookie, "test.book", "formatted_read_grouping_sets", "[]",
		`{"domain":[],"grouping_sets":[["state"],["author_id","state"],[]],`+
			`"aggregates":["pages:sum","__count"],"context":{"uid":1}}`)
	sets, ok := result.([]any)
	if !ok || len(sets) != 3 {
		t.Fatalf("grouping sets = %T %v, want 3 sets", result, result)
	}
	byState := sets[0].([]any)
	if len(byState) != 3 {
		t.Fatalf("state groups = %v, want draft/done/false", byState)
	}
	draft := byState[0].(map[string]any)
	if draft["state"] != "draft" || draft["__count"] != float64(2) || draft["pages:sum"] != float64(15) {
		t.Fatalf("draft group = %v", draft)
	}
	if dom, ok := draft["__extra_domain"].([]any); !ok || len(dom) != 1 {
		t.Fatalf("draft __extra_domain = %v", draft["__extra_domain"])
	}
	cells := sets[1].([]any)
	foundCell := false
	for _, c := range cells {
		cell := c.(map[string]any)
		if cell["state"] == "draft" {
			if pair, ok := cell["author_id"].([]any); ok && len(pair) == 2 && pair[0] == float64(author) {
				foundCell = true
				if cell["pages:sum"] != float64(10) {
					t.Fatalf("author/draft cell pages:sum = %v, want 10", cell["pages:sum"])
				}
			}
		}
	}
	if !foundCell {
		t.Fatalf("no author+draft cell in %v", cells)
	}
	total := sets[2].([]any)
	if len(total) != 1 {
		t.Fatalf("grand-total groups = %v, want 1", total)
	}
	grand := total[0].(map[string]any)
	if grand["__count"] != float64(4) || grand["pages:sum"] != float64(25) {
		t.Fatalf("grand total = %v, want count 4 sum 25", grand)
	}
}

func TestCallKWRequiresAuth(t *testing.T) {
	_, mux, _, _ := seedAndLogin(t)
	rec := rpc(mux, "/web/dataset/call_kw", "call",
		`{"model":"res.users","method":"search_read","args":[[]],"kwargs":{}}`, nil)
	if !strings.Contains(rec.Body.String(), "Access Denied") {
		t.Fatalf("anonymous call_kw must be denied: %s", rec.Body.String())
	}
}

func TestCallKWFieldsAndSearchRead(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)

	result, _ := callKW(t, mux, cookie, "res.users", "fields_get", "[]", "{}")
	fields := result.(map[string]any)
	if _, ok := fields["login"]; !ok {
		t.Fatal("fields_get must contain login")
	}
	// Python field descriptions carry "name"; the web client relies on
	// field.name (e.g. kanban canMoveRecords reads fields[name]).
	if login, ok := fields["login"].(map[string]any); !ok || login["name"] != "login" {
		t.Fatalf("fields_get login def = %v, want name=login", fields["login"])
	}
	if idDef, ok := fields["id"].(map[string]any); !ok || idDef["name"] != "id" {
		t.Fatalf("fields_get id def = %v, want name=id", fields["id"])
	}
	// Stored fields are groupable (graph model drops non-groupable
	// groupby fields before querying).
	if login, ok := fields["login"].(map[string]any); !ok || login["groupable"] != true {
		t.Fatalf("fields_get login groupable = %v, want true", fields["login"])
	}
	if _, leaked := fields["password"]; leaked {
		t.Fatal("fields_get must not expose password")
	}

	result, _ = callKW(t, mux, cookie, "res.users", "search_read",
		`[[["login","=","admin"]]]`, `{"fields":["login","name","company_id"]}`)
	records := result.([]any)
	if len(records) != 1 {
		t.Fatalf("search_read admin = %v", records)
	}
	rec := records[0].(map[string]any)
	if rec["name"] != "Administrator" {
		t.Fatalf("name = %v", rec["name"])
	}
	if _, leaked := rec["password"]; leaked {
		t.Fatal("search_read must not expose password")
	}
	company, ok := rec["company_id"].([]any)
	if !ok || len(company) != 2 || company[1] != "My Company" {
		t.Fatalf("company_id m2o tuple = %#v", rec["company_id"])
	}
}

func TestCallKWCRUDCompany(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)

	result, _ := callKW(t, mux, cookie, "res.company", "create",
		`[{"name":"Acme"}]`, "{}")
	companyID := int(result.(float64))

	result, _ = callKW(t, mux, cookie, "res.company", "search_read",
		`[[["name","ilike","%acm%"]]]`, `{"fields":["name"]}`)
	if len(result.([]any)) != 1 {
		t.Fatalf("ilike search = %v", result)
	}

	callKW(t, mux, cookie, "res.company", "write",
		fmt.Sprintf(`[[%d],{"name":"Acme2"}]`, companyID), "{}")
	result, _ = callKW(t, mux, cookie, "res.company", "read",
		fmt.Sprintf(`[[%d]]`, companyID), `{"fields":["name"]}`)
	if result.([]any)[0].(map[string]any)["name"] != "Acme2" {
		t.Fatalf("after write = %v", result)
	}

	callKW(t, mux, cookie, "res.company", "unlink",
		fmt.Sprintf(`[[%d]]`, companyID), "{}")
	result, _ = callKW(t, mux, cookie, "res.company", "search_count",
		`[[["name","=","Acme2"]]]`, "{}")
	if result.(float64) != 0 {
		t.Fatalf("count after unlink = %v", result)
	}

	// Unknown model / method produce errors, not crashes.
	rec := rpc(mux, "/web/dataset/call_kw", "call",
		`{"model":"no.such","method":"search","args":[[]],"kwargs":{}}`,
		[]*http.Cookie{cookie})
	if !strings.Contains(rec.Body.String(), "error") {
		t.Fatalf("unknown model must error: %s", rec.Body.String())
	}
	rec = rpc(mux, "/web/dataset/call_kw", "call",
		`{"model":"res.users","method":"no_such_method","args":[[]],"kwargs":{}}`,
		[]*http.Cookie{cookie})
	if !strings.Contains(rec.Body.String(), "no_such_method") {
		t.Fatalf("unknown method must error: %s", rec.Body.String())
	}
}

func TestCallKWRelationalCommands(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)

	result, _ := callKW(t, mux, cookie, "test.author", "create",
		`[{"name":"Ada","book_ids":[[0,0,{"title":"B1"}],[0,0,{"title":"B2"}]],"tag_ids":[[0,0,{"name":"T1"}]]}]`, "{}")
	authorID := int(result.(float64))

	result, _ = callKW(t, mux, cookie, "test.author", "read",
		fmt.Sprintf(`[[%d]]`, authorID), `{"fields":["name","book_ids","tag_ids"]}`)
	rec := result.([]any)[0].(map[string]any)
	books := rec["book_ids"].([]any)
	if len(books) != 2 {
		t.Fatalf("book_ids after create commands = %v", books)
	}
	if len(rec["tag_ids"].([]any)) != 1 {
		t.Fatalf("tag_ids after create commands = %v", rec["tag_ids"])
	}

	// Command 6: replace books with just the second one.
	second := int(books[1].(float64))
	callKW(t, mux, cookie, "test.author", "write",
		fmt.Sprintf(`[[%d],{"book_ids":[[6,0,[%d]]]}]`, authorID, second), "{}")
	result, _ = callKW(t, mux, cookie, "test.author", "read",
		fmt.Sprintf(`[[%d]]`, authorID), `{"fields":["book_ids"]}`)
	got := result.([]any)[0].(map[string]any)["book_ids"].([]any)
	if len(got) != 1 || int(got[0].(float64)) != second {
		t.Fatalf("book_ids after set-command = %v, want [%d]", got, second)
	}
	// The dropped book must have its inverse cleared.
	result, _ = callKW(t, mux, cookie, "test.book", "search_read",
		`[[["author_id","=",false]]]`, `{"fields":["title"]}`)
	if len(result.([]any)) != 1 {
		t.Fatalf("dropped book must be orphaned: %v", result)
	}
}

func TestGetViewsSeededAndInheritance(t *testing.T) {
	_, mux, cookie, newEnv := seedAndLogin(t)

	result, _ := callKW(t, mux, cookie, "res.users", "get_views",
		`[[[null,"list"],[null,"form"]]]`, "{}")
	views := result.(map[string]any)
	viewMap := views["views"].(map[string]any)
	listArch := viewMap["list"].(map[string]any)["arch"].(string)
	if !strings.Contains(listArch, `<list`) || !strings.Contains(listArch, `name="login"`) {
		t.Fatalf("seeded list arch = %s", listArch)
	}
	formArch := viewMap["form"].(map[string]any)["arch"].(string)
	if !strings.Contains(formArch, `<form`) {
		t.Fatalf("seeded form arch = %s", formArch)
	}
	if _, ok := views["models"].(map[string]any)["res.users"]; !ok {
		t.Fatal("models must contain res.users fields")
	}

	// Inheritance: extension view adds a field, then renames list string.
	env := newEnv()
	listID := int(viewMap["list"].(map[string]any)["id"].(float64))
	ext1, err := env.Create("ir.ui.view", orm.Attrs{
		"name": "ext1", "model": "res.users", "inherit_id": listID, "priority": 20,
		"arch_base": `<xpath expr="//field[@name='login']" position="after"><field name="lang"/></xpath>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Create("ir.ui.view", orm.Attrs{
		"name": "ext2", "model": "res.users", "inherit_id": ext1, "priority": 30,
		"arch_base": `<xpath expr="//list" position="attributes"><attribute name="string">People</attribute></xpath>`,
	}); err != nil {
		t.Fatal(err)
	}
	result, _ = callKW(t, mux, cookie, "res.users", "get_views",
		`[[[null,"list"]]]`, "{}")
	arch := result.(map[string]any)["views"].(map[string]any)["list"].(map[string]any)["arch"].(string)
	if !strings.Contains(arch, `string="People"`) || !strings.Contains(arch, `name="lang"`) {
		t.Fatalf("composed arch = %s", arch)
	}
	if !strings.Contains(arch, `name="login"`) {
		t.Fatalf("composed arch lost login field: %s", arch)
	}
}

func TestLoadMenus(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)

	result, _ := callKW(t, mux, cookie, "ir.ui.menu", "load_menus", `[false]`, "{}")
	menus := result.(map[string]any)
	root, ok := menus["root"].(map[string]any)
	if !ok || root["name"] != "root" {
		t.Fatalf("root menu = %v", menus["root"])
	}
	foundUsers := false
	foundApps := false
	for _, v := range menus {
		m := v.(map[string]any)
		if m["name"] == "Users" && m["actionModel"] == "ir.actions.act_window" {
			foundUsers = true
			// No stored slug: actionPath must be false (OWL derives
			// action-<id>); regression for /odoo//odoo/action-<id>.
			if m["actionPath"] != false {
				t.Fatalf("Users actionPath = %v, want false", m["actionPath"])
			}
		}
		if m["name"] == "Apps" && m["actionModel"] == "ir.actions.act_window" {
			foundApps = true
		}
		if m["name"] == "Settings" {
			kids := m["children"].([]any)
			if len(kids) != 2 {
				t.Fatalf("Settings children = %v, want Users + Apps", kids)
			}
		}
	}
	if !foundUsers {
		t.Fatalf("Users menu with action not found: %v", menus)
	}
	if !foundApps {
		t.Fatalf("Apps menu with action not found: %v", menus)
	}

	// GET endpoint (used by the webclient bootstrap fetch).
	req := httptest.NewRequest("GET", "/web/webclient/load_menus", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"root"`) {
		t.Fatalf("GET load_menus = %d %s", rec.Code, rec.Body.String())
	}
}

// TestLoadMenusHidesDisabledModuleMenus: a menu whose act_window targets a
// model absent from the registry (its module is disabled) is omitted until
// the module is enabled again.
func TestLoadMenusHidesDisabledModuleMenus(t *testing.T) {
	_, mux, cookie, newEnv := seedAndLogin(t)
	env := newEnv()
	actID, err := env.Create("ir.actions.act_window", orm.Attrs{
		"name": "Hidden App", "res_model": "disabled.model", "view_mode": "list",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Create("ir.ui.menu", orm.Attrs{
		"name": "Hidden App", "action": fmt.Sprintf("ir.actions.act_window,%d", actID),
	}); err != nil {
		t.Fatal(err)
	}
	result, _ := callKW(t, mux, cookie, "ir.ui.menu", "load_menus", `[false]`, "{}")
	for _, v := range result.(map[string]any) {
		if m, ok := v.(map[string]any); ok && m["name"] == "Hidden App" {
			t.Fatalf("menu for disabled model was served: %v", m)
		}
	}
}

// TestAppsViewsExposeEnableButtons checks the seeded Apps views for
// ir.module.module carry the on-demand enable/disable buttons the list and
// form renderers need.
func TestAppsViewsExposeEnableButtons(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)
	result, _ := callKW(t, mux, cookie, "ir.module.module", "get_views",
		`[[[null,"list"],[null,"form"]]]`, "{}")
	views, ok := result.(map[string]any)["views"].(map[string]any)
	if !ok {
		t.Fatalf("get_views result = %v", result)
	}
	for _, kind := range []string{"list", "form"} {
		v, _ := views[kind].(map[string]any)
		arch, _ := v["arch"].(string)
		for _, want := range []string{`name="button_install"`, `name="button_uninstall"`, `name="state"`} {
			if !strings.Contains(arch, want) {
				t.Fatalf("%s arch missing %s: %s", kind, want, arch)
			}
		}
	}
}
