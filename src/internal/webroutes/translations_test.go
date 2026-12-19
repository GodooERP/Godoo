package webroutes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTranslationsEndpoint(t *testing.T) {
	srv, _ := testServer(t)
	mux := http.NewServeMux()
	srv.Register(mux)

	// Full payload when hash is stale/empty.
	req := httptest.NewRequest("GET", "/web/webclient/translations?lang=en_US", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("translations = %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	hash, _ := body["hash"].(string)
	if hash == "" {
		t.Fatal("hash must be non-empty")
	}
	params, _ := body["lang_parameters"].(map[string]any)
	for _, k := range []string{"date_format", "time_format", "decimal_point", "direction", "grouping", "thousands_sep", "week_start"} {
		if params[k] == nil {
			t.Fatalf("lang_parameters missing %q: %v", k, params)
		}
	}
	if _, ok := body["modules"]; !ok {
		t.Fatalf("full payload must include modules: %v", body)
	}

	// Hash short-circuit: only lang+hash.
	req = httptest.NewRequest("GET", "/web/webclient/translations?lang=en_US&hash="+hash, nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var body2 map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body2)
	if _, leaked := body2["modules"]; leaked {
		t.Fatalf("current-hash response must omit modules: %v", body2)
	}

	// session_info translation_hash matches the endpoint hash.
	cookie := loginCookie(t, mux)
	rec = rpc(mux, "/web/session/get_session_info", "call", `{}`, []*http.Cookie{cookie})
	var env struct {
		Result map[string]any `json:"result"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Result["translation_hash"] != hash {
		t.Fatalf("session translation_hash = %v, want %v", env.Result["translation_hash"], hash)
	}
}
