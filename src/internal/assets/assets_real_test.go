package assets_test

import (
	"io/fs"
	"strings"
	"testing"

	"godoo/internal/addons/base"
	"godoo/internal/addons/web"
	"godoo/internal/assets"
)

// TestRealBundlesGenerate generates the real webclient bundles from the
// copied static trees and sanity-checks the output shape.
func TestRealBundlesGenerate(t *testing.T) {
	webFS, err := fs.Sub(web.Static, "static")
	if err != nil {
		t.Fatal(err)
	}
	baseFS, err := fs.Sub(base.Static, "static")
	if err != nil {
		t.Fatal(err)
	}
	p, err := assets.NewProvider(webFS, baseFS)
	if err != nil {
		t.Fatal(err)
	}
	js, err := p.BundleJS("web.assets_web")
	if err != nil {
		t.Fatal(err)
	}
	s := string(js)
	if len(s) < 1_000_000 {
		t.Fatalf("web.assets_web.js suspiciously small: %d bytes", len(s))
	}
	for _, want := range []string{
		`odoo.define("@web/main"`,
		`odoo.define("@web/start"`,
		`registerTemplate("web.WebClient"`,
		`registerTemplate("web.NavBar"`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("real bundle missing %q", want)
		}
	}
	// No untranspiled ESM import/export statements should survive at line
	// starts inside odoo.define wrappers (raw lib files excluded by the
	// line-anchored check on a few known patterns).
	for _, bad := range []string{"\nimport {", "\nimport * as", "\nexport const ", "\nexport function ", "\nexport class "} {
		if strings.Contains(s, bad) {
			t.Fatalf("untranspiled ESM survived: %q", bad)
		}
	}
	css, err := p.BundleCSS("web.assets_web")
	if err != nil {
		t.Fatal(err)
	}
	if len(css) == 0 || !strings.Contains(string(css), "BOOTSTRAP") && !strings.Contains(string(css), "bootstrap") {
		// bootstrap fallback is inserted when scss encountered; plain css
		// files (font-awesome) must be present regardless.
		if !strings.Contains(string(css), "font-awesome") && !strings.Contains(string(css), "FontAwesome") {
			t.Fatalf("css bundle missing expected content (%d bytes)", len(css))
		}
	}
	t.Logf("real bundles: js=%d bytes css=%d bytes", len(js), len(css))
}

// TestLazyBundlesGenerate covers the on-demand lazy bundles the client
// fetches via /web/bundle/<name> (calendar/graph/pivot views): the
// backend_lazy graph+pivot code and the fullcalendar/chartjs libraries.
func TestLazyBundlesGenerate(t *testing.T) {
	webFS, err := fs.Sub(web.Static, "static")
	if err != nil {
		t.Fatal(err)
	}
	baseFS, err := fs.Sub(base.Static, "static")
	if err != nil {
		t.Fatal(err)
	}
	p, err := assets.NewProvider(webFS, baseFS)
	if err != nil {
		t.Fatal(err)
	}

	if hasJS, hasCSS, err := p.BundleKinds("web.fullcalendar_lib"); err != nil || !hasJS || hasCSS {
		t.Fatalf("fullcalendar_lib kinds = js=%v css=%v err=%v, want js only", hasJS, hasCSS, err)
	}
	js, err := p.BundleJS("web.fullcalendar_lib")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), "FullCalendar") {
		t.Fatalf("fullcalendar_lib.js missing FullCalendar (%d bytes)", len(js))
	}

	if hasJS, hasCSS, err := p.BundleKinds("web.assets_backend_lazy"); err != nil || !hasJS || !hasCSS {
		t.Fatalf("backend_lazy kinds = js=%v css=%v err=%v, want js+css", hasJS, hasCSS, err)
	}
	lazyJS, err := p.BundleJS("web.assets_backend_lazy")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"views/graph", "views/pivot"} {
		if !strings.Contains(string(lazyJS), want) {
			t.Fatalf("backend_lazy.js missing %q (%d bytes)", want, len(lazyJS))
		}
	}
	if _, _, err := p.BundleKinds("web.no_such_bundle"); err == nil {
		t.Fatal("BundleKinds for unknown bundle must error")
	}
	t.Logf("lazy bundles: fullcalendar=%d bytes backend_lazy=%d bytes", len(js), len(lazyJS))
}
