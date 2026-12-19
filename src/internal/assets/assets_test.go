package assets

import (
	"strings"
	"testing"
	"testing/fstest"
)

func mustTranspile(t *testing.T, url, src string) string {
	t.Helper()
	out, err := transpileJS(url, src)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTranspileNamedImportAndExports(t *testing.T) {
	out := mustTranspile(t, "/web/static/src/core/x.js", `
import { a, b as c } from "./y";
import { peer } from "@web/core/z";
export const answer = 42;
export function greet() { return a; }
export class Widget {}
export { greet as hi };
const local = peer;
`)
	for _, want := range []string{
		`odoo.define("@web/core/x", ["@web/core/y", "@web/core/z"]`,
		`const { a, b: c } = require("@web/core/y")`,
		`const { peer } = require("@web/core/z")`,
		`const answer = __exports.answer`,
		`__exports.greet = greet; function greet()`,
		`const Widget = __exports.Widget = class Widget`,
		`Object.assign(__exports, {hi: greet})`,
		`return __exports;`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestTranspileDefaultStarUnnamedAndFrom(t *testing.T) {
	out := mustTranspile(t, "/web/static/src/m.js", `
import thing from "@web/core/t";
import * as ns from "@web/core/n";
import "@web/core/setup";
export { x } from "@web/core/x";
export * from "@web/core/all";
export default thing;
`)
	for _, want := range []string{
		`const thing = require("@web/core/t")[Symbol.for("default")]`,
		`const ns = require("@web/core/n")`,
		`require("@web/core/setup")`,
		`{const {x} = require("@web/core/x");Object.assign(__exports, {x})}`,
		`Object.assign(__exports, require("@web/core/all"))`,
		`__exports[Symbol.for("default")] = thing;`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestTranspileDynamicImportAndRelativeDeps(t *testing.T) {
	out := mustTranspile(t, "/web/static/src/a/b.js", `
export async function load() { return import("./c"); }
`)
	if !strings.Contains(out, `Promise.resolve(require("@web/a/c"))`) {
		t.Fatalf("dynamic import not converted:\n%s", out)
	}
	if !strings.Contains(out, `"@web/a/c"`) {
		t.Fatalf("dynamic dep missing:\n%s", out)
	}
}

func TestTranspileGettextRename(t *testing.T) {
	out := mustTranspile(t, "/web/static/src/core/t.js", `
import { _t } from "@web/core/l10n/translation";
export const s = _t("Hello");
`)
	if !strings.Contains(out, "appTranslateFn") ||
		!strings.Contains(out, `const _t = (str, ...args) => appTranslateFn(str, "web", ...args);`) {
		t.Fatalf("_t rename missing:\n%s", out)
	}
}

func TestTranspileGettextWithAppTranslateFnAlsoImported(t *testing.T) {
	// Regression: files importing both _t and appTranslateFn (e.g.
	// emoji_picker.js) previously lost their whole const declaration,
	// breaking _t at runtime and aborting the bundle via the loader.
	out := mustTranspile(t, "/web/static/src/core/emoji_picker/emoji_picker.js", `
import { _t, appTranslateFn } from "@web/core/l10n/translation";
export const label = _t("Frequently used");
export const fn = appTranslateFn;
`)
	for _, want := range []string{
		"__not_defined__",
		"appTranslateFn",
		`const _t = (str, ...args) => appTranslateFn(str, "web", ...args);`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "const { _t,") || strings.Contains(out, "const {_t") {
		t.Fatalf("_t import must be renamed:\n%s", out)
	}
}

func TestURLToModulePath(t *testing.T) {
	for url, want := range map[string]string{
		"/web/static/src/core/x.js":       "@web/core/x",
		"/web/static/src/core/x/index.js": "@web/core/x",
		"/web/static/lib/owl/owl.js":      "@web/../lib/owl/owl",
		"/base/static/src/y.js":           "@base/y",
	} {
		got, err := urlToModulePath(url)
		if err != nil || got != want {
			t.Fatalf("urlToModulePath(%q) = %q, %v; want %q", url, got, err, want)
		}
	}
}

func testProvider(t *testing.T) *Provider {
	t.Helper()
	webFS := fstest.MapFS{
		"src/module_loader.js": {Data: []byte("// @odoo-module ignore\nwindow.__loader = true;")},
		"src/a.js":             {Data: []byte("import { b } from \"./b\";\nexport const a = b;\n")},
		"src/b.js":             {Data: []byte("export const b = 1;\n")},
		"src/tpl.xml": {Data: []byte(`<templates><t t-name="web.TestTpl"><span>hi</span></t>` +
			`<t t-name="web.TestTplExt" t-inherit="web.TestTpl" t-inherit-mode="extension"><xpath expr="//span" position="after"><b>x</b></xpath></t></templates>`)},
		"src/style.css":                        {Data: []byte(".a{color:red} @font-face{src:url('fonts/x.woff2?v=1')}")},
		"src/fonts/x.woff2":                    {Data: []byte("wOF2")},
		"src/style.scss":                       {Data: []byte(".b{color:blue}")},
		"lib/bootstrap/dist/css/bootstrap.css": {Data: []byte("/*BOOTSTRAP*/")},
	}
	p, err := NewProvider(webFS, fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	p.bundles = map[string][]Entry{
		"test.bundle": bundleList(
			file("web/static/src/module_loader.js"),
			file("web/static/src/**/*.js"),
			file("web/static/src/tpl.xml"),
			file("web/static/src/style.css"),
			file("web/static/src/style.scss"),
		),
	}
	return p
}

func TestBundleGenerationJSXMLCSS(t *testing.T) {
	p := testProvider(t)
	js, err := p.BundleJS("test.bundle")
	if err != nil {
		t.Fatal(err)
	}
	s := string(js)
	for _, want := range []string{
		"window.__loader = true;", // raw passthrough (ignore annotation)
		`odoo.define("@web/a", ["@web/b"]`,
		`odoo.define("@web/b", []`,
		"registerTemplate(\"web.TestTpl\", `/web/static/src/tpl.xml`",
		"registerTemplateExtension(\"web.TestTpl\", `/web/static/src/tpl.xml`",
		`xml:space="preserve"`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("bundle js missing %q:\n%s", want, s)
		}
	}
	css, err := p.BundleCSS("test.bundle")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), ".a{color:red}") {
		t.Fatalf("css missing plain file:\n%s", css)
	}
	if !strings.Contains(string(css), "/web/static/src/fonts/x.woff2?v=1") {
		t.Fatalf("css url() not rewritten to absolute static path:\n%s", css)
	}
	if !strings.Contains(string(css), "BOOTSTRAP") {
		t.Fatalf("css missing bootstrap fallback for skipped scss:\n%s", css)
	}
	if strings.Contains(string(css), ".b{color:blue}") {
		t.Fatal("scss content must be skipped without a sass compiler")
	}
}

func TestResolveIncludeRemoveAfterDedupe(t *testing.T) {
	p := testProvider(t)
	p.bundles["test.bundle"] = bundleList(
		file("web/static/src/a.js"),
		file("web/static/src/a.js"), // duplicate: deduped keep-first
		after("web/static/src/a.js", "web/static/src/b.js"),
		remove("web/static/src/b.js"),
		file("web/static/src/style.css"),
	)
	files, err := p.resolve("test.bundle", map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"web/static/src/a.js", "web/static/src/style.css"}
	if len(files) != len(want) {
		t.Fatalf("resolved = %v, want %v", files, want)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Fatalf("resolved[%d] = %q, want %q (%v)", i, files[i], want[i], files)
		}
	}
}
