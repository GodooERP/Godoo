package webroutes

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godoo/internal/addons/base"
	"godoo/internal/addons/web"
	"godoo/internal/assets"
)

// TestHandleBundleDescriptor covers GET /web/bundle/<name>: the lazy
// bundle descriptor the OWL client fetches before loading calendar /
// graph / pivot views. A 404 here surfaces client-side as a hard crash.
func TestHandleBundleDescriptor(t *testing.T) {
	srv, _ := testServer(t)
	webFS, err := fs.Sub(web.Static, "static")
	if err != nil {
		t.Fatal(err)
	}
	baseFS, err := fs.Sub(base.Static, "static")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := assets.NewProvider(webFS, baseFS)
	if err != nil {
		t.Fatal(err)
	}
	srv.Assets = provider
	mux := http.NewServeMux()
	srv.Register(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/web/bundle/web.fullcalendar_lib", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("bundle descriptor status = %d (%s)", rec.Code, rec.Body.String())
	}
	var entries []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatalf("descriptor not JSON: %v", err)
	}
	if len(entries) != 1 || entries[0]["type"] != "script" ||
		entries[0]["src"] != "/web/assets/web.fullcalendar_lib.js" {
		t.Fatalf("descriptor entries = %v", entries)
	}

	// The advertised script must actually generate and contain the lib.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", entries[0]["src"].(string), nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "FullCalendar") {
		t.Fatalf("bundle script status=%d contains FullCalendar=%v",
			rec.Code, strings.Contains(rec.Body.String(), "FullCalendar"))
	}

	// backend_lazy advertises both script and link entries.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/web/bundle/web.assets_backend_lazy", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("backend_lazy descriptor status = %d", rec.Code)
	}
	entries = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("backend_lazy entries = %v, want script+link", entries)
	}

	// Unknown bundle: 404 with an empty JSON list.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/web/bundle/web.no_such_bundle", nil))
	if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("unknown bundle = %d %q, want 404 []", rec.Code, rec.Body.String())
	}
}
