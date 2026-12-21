// Package assets generates Odoo-style asset bundles (JS/CSS/XML templates)
// from the copied web/base static trees, mirroring
// odoo/addons/base/models/assetsbundle.py for the webclient bundles.
package assets

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Provider generates bundles from the web and base static trees.
// Roots are filesystems rooted at each module's static/ directory.
type Provider struct {
	roots   map[string]fs.FS // "web" / "base" -> static root
	bundles map[string][]Entry
	files   []string // all bundle paths, sorted: "web/static/...", "base/static/..."
	cache   map[string][]byte
	mu      sync.Mutex
	// realRoots maps module -> absolute static dir on disk (for the
	// libsass worker); empty when running from embedded FS only.
	realRoots map[string]string
}

// NewProvider builds a Provider over the given static roots.
func NewProvider(webStatic, baseStatic fs.FS) (*Provider, error) {
	p := &Provider{
		roots:   map[string]fs.FS{"web": webStatic, "base": baseStatic},
		bundles: defaultBundles,
		cache:   map[string][]byte{},
	}
	for mod, root := range p.roots {
		if root == nil {
			continue
		}
		err := fs.WalkDir(root, ".", func(pth string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				p.files = append(p.files, mod+"/static/"+pth)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walk %s static: %w", mod, err)
		}
	}
	sort.Strings(p.files)
	return p, nil
}

// NewProviderWithDirs is NewProvider plus the on-disk static directories
// (used by the libsass worker to resolve @imports). Empty/missing dirs
// disable SCSS compilation (bootstrap fallback instead).
func NewProviderWithDirs(webStatic, baseStatic fs.FS, webDir, baseDir string) (*Provider, error) {
	p, err := NewProvider(webStatic, baseStatic)
	if err != nil {
		return nil, err
	}
	p.realRoots = map[string]string{}
	if webDir != "" {
		if st, err := os.Stat(webDir); err == nil && st.IsDir() {
			p.realRoots["web"] = webDir
		}
	}
	if baseDir != "" {
		if st, err := os.Stat(baseDir); err == nil && st.IsDir() {
			p.realRoots["base"] = baseDir
		}
	}
	return p, nil
}

// DefaultRealDirs locates the copied static trees relative to this
// source file (dev-tree deployment).
func DefaultRealDirs() (webDir, baseDir string) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		return "", ""
	}
	srcDir := filepath.Dir(filepath.Dir(filepath.Dir(thisFile))) // src/
	return filepath.Join(srcDir, "internal/addons/web/static"), filepath.Join(srcDir, "internal/addons/base/static")
}

// --- resolving ---

// globMatch matches pattern against path with ** (any segments) and *.
func globMatch(pattern, name string) bool {
	pp := strings.Split(pattern, "/")
	np := strings.Split(name, "/")
	return globParts(pp, np)
}

func globParts(pp, np []string) bool {
	for len(pp) > 0 {
		if pp[0] == "**" {
			if len(pp) == 1 {
				return true
			}
			for i := 0; i <= len(np); i++ {
				if globParts(pp[1:], np[i:]) {
					return true
				}
			}
			return false
		}
		if len(np) == 0 {
			return false
		}
		ok, _ := path.Match(pp[0], np[0])
		if !ok {
			return false
		}
		pp, np = pp[1:], np[1:]
	}
	return len(np) == 0
}

func (p *Provider) expand(pattern string) []string {
	var out []string
	for _, f := range p.files {
		if globMatch(pattern, f) {
			out = append(out, f)
		}
	}
	return out
}

func (p *Provider) resolve(name string, expanding map[string]bool) ([]string, error) {
	entries, ok := p.bundles[name]
	if !ok {
		return nil, fmt.Errorf("unknown bundle %q", name)
	}
	if expanding[name] {
		return nil, fmt.Errorf("bundle include cycle at %q", name)
	}
	expanding[name] = true
	defer delete(expanding, name)

	var files []string
	present := map[string]bool{}
	add := func(fsList []string) {
		for _, f := range fsList {
			if !present[f] {
				present[f] = true
				files = append(files, f)
			}
		}
	}
	insertAfter := func(anchor string, fsList []string) {
		idx := -1
		for i, f := range files {
			if f == anchor {
				idx = i
				break
			}
		}
		if idx < 0 {
			add(fsList)
			return
		}
		var fresh []string
		for _, f := range fsList {
			if !present[f] {
				present[f] = true
				fresh = append(fresh, f)
			}
		}
		var merged []string
		merged = append(merged, files[:idx+1]...)
		merged = append(merged, fresh...)
		merged = append(merged, files[idx+1:]...)
		files = merged
	}
	removeMatching := func(pattern string) {
		var kept []string
		for _, f := range files {
			if globMatch(pattern, f) {
				delete(present, f)
				continue
			}
			kept = append(kept, f)
		}
		files = kept
	}

	for _, e := range entries {
		switch e.Kind {
		case "include":
			sub, err := p.resolve(e.Path, expanding)
			if err != nil {
				return nil, err
			}
			add(sub)
		case "remove":
			removeMatching(e.Path)
		case "after":
			insertAfter(e.Anchor, p.expand(e.Path))
		default: // file
			add(p.expand(e.Path))
		}
	}
	return files, nil
}

func (p *Provider) readFile(bundlePath string) ([]byte, error) {
	// bundlePath: "<mod>/static/<rel>"
	parts := strings.SplitN(bundlePath, "/static/", 2)
	if len(parts) != 2 {
		return nil, fmt.Errorf("bad asset path %q", bundlePath)
	}
	root, ok := p.roots[parts[0]]
	if !ok || root == nil {
		return nil, fmt.Errorf("no static root for module %q", parts[0])
	}
	return fs.ReadFile(root, parts[1])
}

// --- generation ---

func (p *Provider) BundleJS(name string) ([]byte, error) {
	key := "js:" + name
	p.mu.Lock()
	if v, ok := p.cache[key]; ok {
		p.mu.Unlock()
		return v, nil
	}
	p.mu.Unlock()
	out, err := p.generateJS(name)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.cache[key] = out
	p.mu.Unlock()
	return out, nil
}

func (p *Provider) BundleCSS(name string) ([]byte, error) {
	key := "css:" + name
	p.mu.Lock()
	if v, ok := p.cache[key]; ok {
		p.mu.Unlock()
		return v, nil
	}
	p.mu.Unlock()
	out, err := p.generateCSS(name)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.cache[key] = out
	p.mu.Unlock()
	return out, nil
}

// BundleKinds reports whether a bundle resolves to any JS (or XML
// template) files and/or any CSS/SCSS files. Used by the /web/bundle
// descriptor endpoint to advertise generated bundle URLs.
func (p *Provider) BundleKinds(name string) (hasJS, hasCSS bool, err error) {
	files, err := p.resolve(name, map[string]bool{})
	if err != nil {
		return false, false, err
	}
	for _, f := range files {
		switch {
		case strings.HasSuffix(f, ".js"), strings.HasSuffix(f, ".xml"):
			hasJS = true
		case strings.HasSuffix(f, ".css"), strings.HasSuffix(f, ".scss"):
			hasCSS = true
		}
	}
	return hasJS, hasCSS, nil
}

func (p *Provider) generateJS(name string) ([]byte, error) {
	files, err := p.resolve(name, map[string]bool{})
	if err != nil {
		return nil, err
	}
	var parts []string
	var xmlFiles []string
	for _, f := range files {
		switch {
		case strings.HasSuffix(f, ".js"):
			content, err := p.readFile(f)
			if err != nil {
				slog.Warn("asset missing, skipping", "file", f, "err", err)
				continue
			}
			url := "/" + f
			text := string(content)
			if isOdooModule(url, text) {
				converted, err := transpileJS(url, text)
				if err != nil {
					slog.Warn("transpile failed, serving raw", "file", f, "err", err)
					converted = text
				}
				text = converted
			}
			parts = append(parts, fmt.Sprintf("/* %s */\n%s", f, text))
		case strings.HasSuffix(f, ".xml"):
			xmlFiles = append(xmlFiles, f)
		}
	}
	var buf bytes.Buffer
	buf.WriteString(strings.Join(parts, ";\n"))
	if len(xmlFiles) > 0 {
		tpls, err := p.generateXMLBundle(name, xmlFiles)
		if err != nil {
			slog.Warn("xml bundle generation failed", "bundle", name, "err", err)
		} else {
			buf.WriteString("\n")
			buf.WriteString(tpls)
		}
	}
	return buf.Bytes(), nil
}

type tplElement struct {
	name        string
	inherit     string
	inheritMode string
	raw         string
}

func parseTemplateElements(content string) ([]tplElement, error) {
	dec := xml.NewDecoder(strings.NewReader(content))
	type frame struct {
		name  string
		start int
		attrs map[string]string
	}
	var stack []frame
	var out []tplElement
	for {
		start := dec.InputOffset()
		tok, err := dec.Token()
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			attrs := map[string]string{}
			for _, a := range t.Attr {
				attrs[a.Name.Local] = a.Value
			}
			stack = append(stack, frame{t.Name.Local, int(start), attrs})
		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			fr := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if len(stack) == 1 { // child of the <templates>/<template>/<odoo> root
				raw := content[fr.start:int(dec.InputOffset())]
				out = append(out, tplElement{
					name:        fr.attrs["t-name"],
					inherit:     fr.attrs["t-inherit"],
					inheritMode: fr.attrs["t-inherit-mode"],
					raw:         raw,
				})
			}
		}
	}
	return out, nil
}

func injectSpacePreserve(raw string) string {
	if strings.Contains(raw, "xml:space") {
		return raw
	}
	end := -1
	var quote rune
	for i, r := range raw {
		if quote != 0 {
			if r == quote {
				quote = 0
			}
			continue
		}
		if r == '"' || r == '\'' {
			quote = r
			continue
		}
		if r == '>' {
			end = i
			break
		}
	}
	if end < 0 {
		return raw
	}
	insertAt := end
	if end > 0 && raw[end-1] == '/' {
		insertAt = end - 1
	}
	return raw[:insertAt] + ` xml:space="preserve"` + raw[insertAt:]
}

func escapeTemplateLiteral(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "`", "\\`")
	s = strings.ReplaceAll(s, "${", "\\${")
	return s
}

func (p *Provider) generateXMLBundle(bundle string, xmlFiles []string) (string, error) {
	var lines []string
	names := map[string]bool{}
	var primaryParents, extensionParents []string
	seenPP, seenEP := map[string]bool{}, map[string]bool{}
	addParent := func(list *[]string, seen map[string]bool, v string) {
		if !seen[v] {
			seen[v] = true
			*list = append(*list, v)
		}
	}
	for _, f := range xmlFiles {
		content, err := p.readFile(f)
		if err != nil {
			slog.Warn("xml asset missing, skipping", "file", f, "err", err)
			continue
		}
		elems, err := parseTemplateElements(string(content))
		if err != nil {
			slog.Warn("xml asset parse failed, skipping", "file", f, "err", err)
			continue
		}
		url := "/" + f
		for _, el := range elems {
			tpl := escapeTemplateLiteral(injectSpacePreserve(el.raw))
			if el.inherit != "" && el.inheritMode == "extension" {
				addParent(&extensionParents, seenEP, el.inherit)
				lines = append(lines, fmt.Sprintf("registerTemplateExtension(%s, `%s`, `%s`);",
					strconvQuote(el.inherit), url, tpl))
			} else if el.name != "" {
				names[el.name] = true
				if el.inherit != "" {
					addParent(&primaryParents, seenPP, el.inherit)
				}
				lines = append(lines, fmt.Sprintf("registerTemplate(%s, `%s`, `%s`);",
					strconvQuote(el.name), url, tpl))
			} else {
				slog.Warn("template without t-name skipped", "file", f)
			}
		}
	}
	var missingPrimary []string
	for _, parent := range primaryParents {
		if !names[parent] {
			missingPrimary = append(missingPrimary, parent)
		}
	}
	var missingExt []string
	for _, parent := range extensionParents {
		if !names[parent] {
			missingExt = append(missingExt, parent)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nodoo.define(%s, [\"@web/core/templates\"], function(require) {\n\"use strict\";\nconst { checkPrimaryTemplateParents, registerTemplate, registerTemplateExtension } = require(\"@web/core/templates\");\n/* %s */\n", strconvQuote(bundle+".bundle.xml"), bundle)
	b.WriteString(strings.Join(lines, "\n"))
	if len(missingPrimary) > 0 {
		raw, _ := json.Marshal(missingPrimary)
		fmt.Fprintf(&b, "\ncheckPrimaryTemplateParents(%s);", raw)
	}
	if len(missingExt) > 0 {
		fmt.Fprintf(&b, "\nconsole.error(%s);", strconvQuote("Missing (extension) parent templates: "+strings.Join(missingExt, ", ")))
	}
	b.WriteString("\n});\n")
	return b.String(), nil
}

func strconvQuote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

var reCSSURL = regexp.MustCompile(`url\(\s*(['"]?)([^'")]*)(['"]?)\s*\)`)

// rewriteCSSURLs makes relative url(...) references absolute
// (/web/static/... or /base/static/...) resolved against the CSS file's
// own directory, mirroring Odoo's asset URL fixing. Query/fragment
// suffixes are preserved; absolute/data/http URLs are untouched.
func (p *Provider) rewriteCSSURLs(content string, sourceBundlePath string) string {
	dir := path.Dir(sourceBundlePath)
	fileSet := map[string]bool{}
	for _, f := range p.files {
		fileSet[f] = true
	}
	return reCSSURL.ReplaceAllStringFunc(content, func(m string) string {
		g := reCSSURL.FindStringSubmatch(m)
		target := g[2]
		if target == "" || strings.HasPrefix(target, "/") || strings.HasPrefix(target, "http:") ||
			strings.HasPrefix(target, "https:") || strings.HasPrefix(target, "data:") {
			return m
		}
		suffix := ""
		cleanTarget := target
		if i := strings.IndexAny(cleanTarget, "?#"); i >= 0 {
			suffix = cleanTarget[i:]
			cleanTarget = cleanTarget[:i]
		}
		resolved := path.Join(dir, cleanTarget)
		if !fileSet[resolved] {
			return m
		}
		mod := strings.SplitN(resolved, "/static/", 2)
		if len(mod) != 2 {
			return m
		}
		abs := "/" + mod[0] + "/static/" + mod[1] + suffix
		quote := g[1]
		return "url(" + quote + abs + quote + ")"
	})
}

// --- libsass worker (same library Odoo's ScssStylesheetAsset uses) ---

var (
	libsassOnce   sync.Once
	libsassPython string
)

// libsassPythonPath finds a Python with libsass installed: searches
// upward from cwd and from this source file for venv/odoo-core (the
// reference venv in this workspace), then PATH python3.
func libsassPythonPath() string {
	libsassOnce.Do(func() {
		var starts []string
		if cwd, err := os.Getwd(); err == nil {
			starts = append(starts, cwd)
		}
		if _, thisFile, _, ok := runtime.Caller(0); ok {
			starts = append(starts, filepath.Dir(thisFile))
		}
		var candidates []string
		for _, start := range starts {
			for dir := start; ; dir = filepath.Dir(dir) {
				candidates = append(candidates,
					filepath.Join(dir, "venv/odoo-core/bin/python"),
					filepath.Join(dir, "venv/bin/python"))
				if filepath.Dir(dir) == dir {
					break
				}
			}
		}
		if p, err := exec.LookPath("python3"); err == nil {
			candidates = append(candidates, p)
		}
		seen := map[string]bool{}
		for _, cand := range candidates {
			if seen[cand] {
				continue
			}
			seen[cand] = true
			if st, err := os.Stat(cand); err != nil || st.IsDir() {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			err := exec.CommandContext(ctx, cand, "-c", "import sass").Run()
			cancel()
			if err == nil {
				libsassPython = cand
				return
			}
		}
	})
	return libsassPython
}

const libsassWorkerScript = `
import sys, json, os, sass
data = json.load(sys.stdin)
boot = data["bootstrap_path"]
roots = data["include_paths"]
def importer(path, *args):
    parent, file = os.path.split(path)
    parts = [p for p in parent.split(os.sep) if p not in ("", ".")]
    for b in [boot] + roots:
        base = os.path.join(b, *parts) if parts else b
        for cand in [os.path.join(base, file), os.path.join(base, file + ".scss"),
                     os.path.join(base, "_" + file), os.path.join(base, "_" + file + ".scss"),
                     os.path.join(base, file + ".css")]:
            if os.path.isfile(cand):
                return [(cand,)]
    return []
try:
    out = sass.compile(string=data["source"], include_paths=roots,
                       importers=[(0, importer)], output_style="expanded", precision=8)
except Exception as e:
    sys.stderr.write(str(e))
    sys.exit(1)
sys.stdout.write(out)
`

type scssSource struct {
	id     string // bundle path, used as the /* id */ marker
	source string
}

// compileSCSS compiles all bundle SCSS concatenated (Odoo's preprocess_css
// model: variables/mixins flow across files in bundle order) via libsass
// and splits the output back per-file by marker comments. Returns
// (chunks, ok); ok=false when no compiler is available or compilation fails.
func (p *Provider) compileSCSS(sources []scssSource) (map[string]string, bool) {
	python := libsassPythonPath()
	if python == "" || len(p.realRoots) == 0 {
		return nil, false
	}
	webDir := p.realRoots["web"]
	baseDir := p.realRoots["base"]
	bootstrapPath := filepath.Join(webDir, "lib/bootstrap/scss")
	includePaths := []string{webDir, filepath.Join(webDir, "src"), baseDir, bootstrapPath}
	var joined strings.Builder
	for _, s := range sources {
		fmt.Fprintf(&joined, "/*! %s */\n%s\n", s.id, s.source)
	}
	payload, _ := json.Marshal(map[string]any{
		"source":         joined.String(),
		"include_paths":  includePaths,
		"bootstrap_path": bootstrapPath,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-c", libsassWorkerScript)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		slog.Warn("libsass compilation failed, falling back", "err", err, "detail", strings.TrimSpace(stderr.String())[:min(400, len(stderr.String()))])
		return nil, false
	}
	return splitCompiledCSS(stdout.String()), true
}

var reCSSMarker = regexp.MustCompile(`(?m)^/\*!\s+(\S+)\s*\*/$`)

func splitCompiledCSS(css string) map[string]string {
	locs := reCSSMarker.FindAllStringSubmatchIndex(css, -1)
	out := map[string]string{}
	for i, loc := range locs {
		id := css[loc[2]:loc[3]]
		end := len(css)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		out[id] = css[loc[1]:end]
	}
	return out
}

func (p *Provider) generateCSS(name string) ([]byte, error) {
	files, err := p.resolve(name, map[string]bool{})
	if err != nil {
		return nil, err
	}
	// Collect SCSS sources (url()-rewritten, bundle order) for one
	// concatenated libsass compile, like Odoo's preprocess_css.
	var scssSources []scssSource
	scssSet := map[string]bool{}
	for _, f := range files {
		if !strings.HasSuffix(f, ".scss") {
			continue
		}
		content, err := p.readFile(f)
		if err != nil {
			slog.Warn("asset missing, skipping", "file", f, "err", err)
			continue
		}
		scssSources = append(scssSources, scssSource{id: f, source: p.rewriteCSSURLs(string(content), f)})
		scssSet[f] = true
	}
	compiled := map[string]string{}
	haveCompiled := false
	if len(scssSources) > 0 {
		compiled, haveCompiled = p.compileSCSS(scssSources)
	}
	var parts []string
	skippedSCSS := 0
	bootstrapInserted := false
	for _, f := range files {
		switch {
		case strings.HasSuffix(f, ".css"):
			content, err := p.readFile(f)
			if err != nil {
				slog.Warn("asset missing, skipping", "file", f, "err", err)
				continue
			}
			parts = append(parts, fmt.Sprintf("/* %s */\n%s", f, p.rewriteCSSURLs(string(content), f)))
		case strings.HasSuffix(f, ".scss"):
			if haveCompiled {
				if chunk, ok := compiled[f]; ok && strings.TrimSpace(chunk) != "" {
					parts = append(parts, chunk)
				}
				continue
			}
			skippedSCSS++
			if !bootstrapInserted {
				// No sass compiler: fall back to the precompiled bootstrap
				// CSS shipped in the copied tree, once, at the first SCSS.
				bootPath := "web/static/lib/bootstrap/dist/css/bootstrap.css"
				if content, err := p.readFile(bootPath); err == nil {
					parts = append(parts, "/* bootstrap fallback (no sass available) */\n"+p.rewriteCSSURLs(string(content), bootPath))
					bootstrapInserted = true
				}
			}
		}
	}
	if skippedSCSS > 0 {
		slog.Warn("css bundle skipped scss files (no sass compiler)", "bundle", name, "count", skippedSCSS)
	}
	return []byte(strings.Join(parts, "\n")), nil
}
