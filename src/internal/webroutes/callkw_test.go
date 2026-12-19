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
	if err := SeedMetadata(newEnv(), srv.Registry.Loaded); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.Register(mux)
	cookie := loginCookie(t, mux)
	return srv, mux, cookie, newEnv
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
		if m["name"] == "Settings" {
			kids := m["children"].([]any)
			if len(kids) != 1 {
				t.Fatalf("Settings children = %v", kids)
			}
		}
	}
	if !foundUsers {
		t.Fatalf("Users menu with action not found: %v", menus)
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
