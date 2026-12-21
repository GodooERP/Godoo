package webroutes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"godoo/internal/addons/base"
	"godoo/internal/config"
	"godoo/internal/orm"
	"godoo/internal/session"
)

func testRelModule() *orm.Module {
	return &orm.Module{Name: "testrel", Models: []orm.ModelDef{
		{
			Name: "test.author",
			Fields: []orm.FieldDef{
				orm.Char("name", nil),
				orm.One2many("book_ids", "test.book", "author_id", nil),
				orm.FieldDef{Name: "tag_ids", Type: "many2many", Attrs: orm.Attrs{"comodel": "test.tag"}},
			},
		},
		{
			Name: "test.book",
			Fields: []orm.FieldDef{
				orm.Char("title", nil),
				orm.Many2one("author_id", "test.author", nil),
				{Name: "state", Type: "selection", Attrs: orm.Attrs{"selection": []string{"draft", "done"}}},
				{Name: "pages", Type: "integer", Attrs: orm.Attrs{"default": 0}},
			},
		},
		{
			Name:   "test.tag",
			Fields: []orm.FieldDef{orm.Char("name", nil)},
		},
	}}
}

func testServer(t *testing.T) (*Server, func() *orm.Env) {
	t.Helper()
	reg, err := orm.LoadRegistry(map[string]*orm.Module{
		"base": base.Module(), "testrel": testRelModule(),
	}, []string{"base", "testrel"})
	if err != nil {
		t.Fatal(err)
	}
	mem := orm.NewMemoryStore()
	newEnv := func() *orm.Env { return orm.NewEnvironmentWithStore(reg, mem) }
	if err := SeedAdmin(newEnv()); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DBName: "godoo_backend", HTTPPort: 8070}
	srv, err := New(cfg, reg, session.NewMemoryStore(session.DefaultTTL), newEnv)
	if err != nil {
		t.Fatal(err)
	}
	return srv, newEnv
}

func doReq(handler http.Handler, method, path string, form url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "session_id" && c.Value != "" {
			return c
		}
	}
	t.Fatal("no session_id cookie in response")
	return nil
}

func csrfOf(t *testing.T, html string) string {
	t.Helper()
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(html)
	if m == nil {
		t.Fatalf("no csrf_token in page:\n%s", html)
	}
	return m[1]
}

func rpc(handler http.Handler, path, method, params string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	body := strings.NewReader(`{"jsonrpc":"2.0","method":"call","params":` + params + `,"id":1}`)
	req := httptest.NewRequest("POST", path, body)
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestLoginFlowAndSessionRPC(t *testing.T) {
	srv, _ := testServer(t)
	mux := http.NewServeMux()
	srv.Register(mux)

	// 1. Login page: 200, CSRF, anon session cookie, bootstrap link.
	rec := doReq(mux, "GET", "/web/login", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("GET /web/login = %d", rec.Code)
	}
	csrf := csrfOf(t, rec.Body.String())
	anon := sessionCookie(t, rec)
	if !strings.Contains(rec.Body.String(), "/web/static/lib/bootstrap/dist/css/bootstrap.css") {
		t.Fatal("login page must link copied bootstrap css")
	}

	// 2. Wrong password: re-render with error, still 200.
	rec = doReq(mux, "POST", "/web/login", url.Values{
		"csrf_token": {csrf}, "login": {"admin"}, "password": {"nope"},
	}, []*http.Cookie{anon})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Wrong login/password") {
		t.Fatalf("wrong password: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Correct password (admin/admin seeded default): 303 to /web, rotated sid.
	rec = doReq(mux, "POST", "/web/login", url.Values{
		"csrf_token": {csrf}, "login": {"admin"}, "password": {"admin"},
	}, []*http.Cookie{anon})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("correct login = %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/web" {
		t.Fatalf("redirect = %q, want /web", loc)
	}
	authed := sessionCookie(t, rec)
	if authed.Value == anon.Value {
		t.Fatal("session id must rotate on login")
	}

	// 4. authenticate RPC with wrong db → AccessError envelope.
	rec = rpc(mux, "/web/session/authenticate", "call",
		`{"db":"other_db","login":"admin","password":"admin"}`, nil)
	if !strings.Contains(rec.Body.String(), "Database not found.") {
		t.Fatalf("wrong-db authenticate: %s", rec.Body.String())
	}

	// 5. authenticate RPC correct → session_info payload + uid.
	rec = rpc(mux, "/web/session/authenticate", "call",
		`{"db":"godoo_backend","login":"admin","password":"admin"}`, nil)
	var env1 struct {
		Result map[string]any `json:"result"`
		Error  any            `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env1); err != nil {
		t.Fatal(err)
	}
	if env1.Error != nil {
		t.Fatalf("authenticate error: %s", rec.Body.String())
	}
	if env1.Result["username"] != "admin" || env1.Result["db"] != "godoo_backend" {
		t.Fatalf("authenticate result = %v", env1.Result)
	}
	uid, _ := env1.Result["uid"].(float64)
	if uid == 0 {
		t.Fatalf("uid must be non-zero: %v", env1.Result["uid"])
	}

	// 6. get_session_info: rejected without cookie, accepted with.
	rec = rpc(mux, "/web/session/get_session_info", "call", `{}`, nil)
	if !strings.Contains(rec.Body.String(), "Access Denied") {
		t.Fatalf("anonymous get_session_info must be denied: %s", rec.Body.String())
	}
	rec = rpc(mux, "/web/session/get_session_info", "call", `{}`, []*http.Cookie{authed})
	if !strings.Contains(rec.Body.String(), `"username":"admin"`) {
		t.Fatalf("authed get_session_info: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"support_url":"https://github.com/lucyjones2059/Godoo"`) {
		t.Fatalf("support_url must point at the Godoo repo: %s", rec.Body.String())
	}

	// 7. destroy → subsequent get_session_info denied.
	rec = rpc(mux, "/web/session/destroy", "call", `{}`, []*http.Cookie{authed})
	if rec.Code != 200 {
		t.Fatalf("destroy = %d", rec.Code)
	}
	rec = rpc(mux, "/web/session/get_session_info", "call", `{}`, []*http.Cookie{authed})
	if !strings.Contains(rec.Body.String(), "Access Denied") {
		t.Fatalf("after destroy must be denied: %s", rec.Body.String())
	}
}

func TestLoginSurvivesSessionLossViaCsrfCookie(t *testing.T) {
	srv, _ := testServer(t)
	mux := http.NewServeMux()
	srv.Register(mux)

	// Render login page, keep cookies (session_id + csrf_token) and token.
	rec := doReq(mux, "GET", "/web/login", nil, nil)
	csrf := csrfOf(t, rec.Body.String())
	var cookies []*http.Cookie
	for _, c := range rec.Result().Cookies() {
		cookies = append(cookies, c)
	}
	if len(cookies) != 2 {
		t.Fatalf("expected session_id + csrf_token cookies, got %d", len(cookies))
	}
	// Simulate server restart: in-memory sessions gone, browser cookies remain.
	for _, c := range cookies {
		if c.Name == "session_id" {
			srv.Sessions.Destroy(c.Value)
		}
	}
	// POST with the pre-restart token must succeed via the csrf cookie.
	rec = doReq(mux, "POST", "/web/login", url.Values{
		"csrf_token": {csrf}, "login": {"admin"}, "password": {"admin"},
	}, cookies)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("stale-session login = %d, want 303; body=%s", rec.Code, rec.Body.String())
	}
	// A genuinely wrong token still gets the recoverable re-render (200).
	rec = doReq(mux, "POST", "/web/login", url.Values{
		"csrf_token": {"bogus"}, "login": {"admin"}, "password": {"admin"},
	}, cookies)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "session has expired") {
		t.Fatalf("bogus token = %d, want fresh login page: %s", rec.Code, rec.Body.String())
	}
}

func TestSeedAdminIdempotentAndPasswordNotPlaintext(t *testing.T) {
	srv, newEnv := testServer(t)
	_ = srv
	if err := SeedAdmin(newEnv()); err != nil {
		t.Fatal(err)
	}
	env := newEnv()
	ids := env.Store.Search("res.users", "login", "admin")
	if len(ids) != 1 {
		t.Fatalf("admin users = %v, want exactly 1 after double seed", ids)
	}
	user, _ := env.Store.Get("res.users", ids[0])
	pw, _ := user["password"].(string)
	if pw == "admin" || !strings.HasPrefix(pw, "pbkdf2-sha512$") {
		t.Fatalf("stored password must be a pbkdf2 hash, got %q", pw)
	}
}

func TestWebClientRedirectsAnonymousToLogin(t *testing.T) {
	srv, _ := testServer(t)
	mux := http.NewServeMux()
	srv.Register(mux)
	rec := doReq(mux, "GET", "/web", nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/web/login") {
		t.Fatalf("anonymous /web = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	// Deep-link reloads (router URLs like /odoo/action-<id>) must hit the
	// bootstrap handler too, not 404.
	rec = doReq(mux, "GET", "/odoo/action-1001", nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/web/login") {
		t.Fatalf("anonymous /odoo/action-1001 = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
}
