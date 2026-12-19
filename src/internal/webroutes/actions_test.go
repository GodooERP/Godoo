package webroutes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godoo/internal/orm"
)

func seededActionID(t *testing.T, newEnv func() *orm.Env) int {
	t.Helper()
	ids := newEnv().Store.Search("ir.actions.act_window", "res_model", "res.users")
	if len(ids) == 0 {
		t.Fatal("seeded users action missing")
	}
	return ids[0]
}

func TestActionLoadActWindow(t *testing.T) {
	_, mux, cookie, newEnv := seedAndLogin(t)
	actionID := seededActionID(t, newEnv)

	rec := rpc(mux, "/web/action/load", "call",
		fmt.Sprintf(`{"action_id":%d,"context":{}}`, actionID),
		[]*http.Cookie{cookie})
	body := rec.Body.String()
	if !strings.Contains(body, `"type":"ir.actions.act_window"`) ||
		!strings.Contains(body, `"res_model":"res.users"`) ||
		!strings.Contains(body, `"domain":[]`) {
		t.Fatalf("action/load result = %s", body)
	}
	if !strings.Contains(body, `"list"`) || !strings.Contains(body, `"form"`) {
		t.Fatalf("action/load views missing list/form: %s", body)
	}
	// No stored slug: path must be false so OWL builds /odoo/action-<id>
	// itself (regression: /odoo//odoo/action-<id> double prefix).
	if !strings.Contains(body, `"path":false`) {
		t.Fatalf("action/load path must be false without slug: %s", body)
	}

	// Slug ref: stored path slug resolves and round-trips.
	slugID, err := newEnv().Create("ir.actions.act_window", orm.Attrs{
		"name": "SlugUsers", "res_model": "res.users", "path": "my-users",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = slugID
	rec = rpc(mux, "/web/action/load", "call",
		`{"action_id":"my-users"}`, []*http.Cookie{cookie})
	if !strings.Contains(rec.Body.String(), `"path":"my-users"`) {
		t.Fatalf("slug action/load = %s", rec.Body.String())
	}

	// Stored Python domain expression -> explicit unsupported error (no eval).
	env := newEnv()
	badID, err := env.Create("ir.actions.act_window", orm.Attrs{
		"name": "Bad", "res_model": "res.users", "domain": "[('login','=','x')]",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = rpc(mux, "/web/action/load", "call",
		fmt.Sprintf(`{"action_id":%d}`, badID), []*http.Cookie{cookie})
	if !strings.Contains(rec.Body.String(), "not supported") {
		t.Fatalf("python domain must be rejected: %s", rec.Body.String())
	}

	// Nonexistent action -> does-not-exist error.
	rec = rpc(mux, "/web/action/load", "call",
		`{"action_id":987654}`, []*http.Cookie{cookie})
	if !strings.Contains(rec.Body.String(), "does not exist") {
		t.Fatalf("missing action must error: %s", rec.Body.String())
	}

	// Breadcrumbs for the seeded action at list level (no resId).
	rec = rpc(mux, "/web/action/load_breadcrumbs", "call",
		fmt.Sprintf(`{"actions":[{"action":%d}]}`, actionID), []*http.Cookie{cookie})
	if !strings.Contains(rec.Body.String(), "Users") {
		t.Fatalf("breadcrumbs = %s", rec.Body.String())
	}
}

func TestMiscEndpoints(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)

	// version_info (auth none JSON-RPC shape used by rpc service).
	rec := rpc(mux, "/web/webclient/version_info", "call", `{}`, nil)
	if !strings.Contains(rec.Body.String(), `"server_version":"19.0"`) {
		t.Fatalf("version_info = %s", rec.Body.String())
	}

	// service worker script.
	req := httptest.NewRequest("GET", "/web/service-worker.js", nil)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req)
	if rec2.Code != 200 || rec2.Body.Len() == 0 {
		t.Fatalf("service-worker = %d len=%d", rec2.Code, rec2.Body.Len())
	}

	// image placeholders always 200 png.
	for _, path := range []string{
		"/web/image?model=res.users&field=avatar_128&id=1001",
		"/web/image/res.partner/null/avatar_128",
		"/web/binary/company_logo",
	} {
		req := httptest.NewRequest("GET", path, nil)
		req = req.WithContext(req.Context())
		rec3 := httptest.NewRecorder()
		mux.ServeHTTP(rec3, req)
		if rec3.Code != 200 || !strings.HasPrefix(rec3.Header().Get("Content-Type"), "image/") {
			t.Fatalf("%s = %d ct=%q", path, rec3.Code, rec3.Header().Get("Content-Type"))
		}
	}
	_ = cookie
}
