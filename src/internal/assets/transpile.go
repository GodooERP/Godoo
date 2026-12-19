package assets

import (
	"fmt"
	"regexp"
	"strings"
)

// Javascript transpilation: a Go port of the regex transforms in
// odoo/tools/js_transpiler.py (ES modules -> odoo.define wrappers),
// plus one documented adaptation: dynamic import(x) becomes
// Promise.resolve(require(x)) (the Python transpiler leaves bare-specifier
// dynamic imports untouched, which cannot resolve in a classic script
// bundle; in-bundle modules resolve through the odoo loader).

type orderedSet struct {
	seen map[string]bool
	list []string
}

func newOrderedSet() *orderedSet { return &orderedSet{seen: map[string]bool{}} }
func (s *orderedSet) add(v string) {
	if v == "" || s.seen[v] {
		return
	}
	s.seen[v] = true
	s.list = append(s.list, v)
}

var (
	reLegacyDefaultImport = regexp.MustCompile(`(?m)^(\s*)import\s+([\w$]+)\s+from\s+(["'` + "`" + `][^@\."'` + "`" + `][^"'` + "`" + `]*["'` + "`" + `])`)
	reBasicImport         = regexp.MustCompile(`(?m)^(\s*)import\s+(\{[\s\w$,]+\})\s+from\s+(["'` + "`" + `][^"'` + "`" + `]+["'` + "`" + `])`)
	reDefaultAndNamed     = regexp.MustCompile(`(?m)^(\s*)import\s+([\w$]+)\s*,\s*(\{[\s\w$,]+\})\s*from\s+(["'` + "`" + `][^"'` + "`" + `]+["'` + "`" + `])`)
	reDefaultAndStar      = regexp.MustCompile(`(?m)^(\s*)import\s+([\w$]+)\s*,\s*\*\s+as\s+([\w$]+)\s*from\s+([^\n;]+)`)
	reDefaultImport       = regexp.MustCompile(`(?m)^(\s*)import\s+([\w$]+)\s+from\s+(["'` + "`" + `][^"'` + "`" + `]+["'` + "`" + `])`)
	reStarImport          = regexp.MustCompile(`(?m)^(\s*)import\s+\*\s+as\s+([\w$]+)\s+from\s+([^\n;]+)`)
	reUnnamedImport       = regexp.MustCompile(`(?m)^(\s*)import\s+([^\n;]+)`)
	reExportFrom          = regexp.MustCompile(`(?m)^(\s*)export\s*(\{[\w$\s,]+\})\s+from\s+(["'` + "`" + `][^"'` + "`" + `]+["'` + "`" + `])`)
	reStarFrom            = regexp.MustCompile(`(?m)^(\s*)export\s*\*\s+from\s*(["'` + "`" + `][^"'` + "`" + `]+["'` + "`" + `])`)
	reExportFunction      = regexp.MustCompile(`(?m)^(\s*)export\s+((?:async\s+)?function)\s+([\w$]+)`)
	reExportClass         = regexp.MustCompile(`(?m)^(\s*)export\s+(class)\s+([\w$]+)`)
	reExportVar           = regexp.MustCompile(`(?m)^(\s*)export\s+(let|const|var)\s+([\w$]+)`)
	reExportObject        = regexp.MustCompile(`(?m)^(\s*)export\s*(\{[\w$\s,]+\})`)
	reExportFunctionDef   = regexp.MustCompile(`(?m)^(\s*)export\s+default\s+((?:async\s+)?function)\s+([\w$]+)`)
	reExportClassDef      = regexp.MustCompile(`(?m)^(\s*)export\s+default\s+(class)\s+([\w$]+)`)
	reExportVarDef        = regexp.MustCompile(`(?m)^(\s*)export\s+default\s+(let|const|var)\s+([\w$]+)`)
	reExportDefault       = regexp.MustCompile(`(?m)^(\s*)export\s+default(\s+[\w$]+\s*=)?`)
	reIndexRequire        = regexp.MustCompile(`require\s*\(\s*(["'` + "`" + `][^"'` + "`" + `]*/index/?["'` + "`" + `])\s*\)`)
	reRequireCall         = regexp.MustCompile(`(?m)^[^/*\n]*require\((["'` + "`" + `])([^"'` + "`" + `]+)["'` + "`" + `]\)`)
	reDynamicImport       = regexp.MustCompile(`import\((["'` + "`" + `])([^"'` + "`" + `]+)["'` + "`" + `]\)`)
	reOdooModule          = regexp.MustCompile(`(?s)^\s*/(?:\*|/).*?@odoo-module(?:\s+(ignore))?(?:\s+alias=([^\s*]+))?(?:\s+default=([\w$]+))?`)
	reGettextImport       = regexp.MustCompile(`(?m)^\s*const\s*\{[^}]*\b(_t)\b[^}]*\}\s*=\s*require\("@web/core/l10n/translation"\);`)
	reAppTranslateImport  = regexp.MustCompile(`(?m)^\s*const\s*\{[^}]*\b(appTranslateFn)\b[^}]*\}\s*=\s*require\("@web/core/l10n/translation"\);`)
)

func convertAs(val string) string {
	parts := strings.Split(val, " as ")
	if len(parts) < 2 {
		return strings.TrimSpace(val)
	}
	return strings.TrimSpace(parts[1]) + ": " + strings.TrimSpace(parts[0])
}

func removeAs(val string) string {
	parts := strings.Split(val, " as ")
	return strings.TrimSpace(parts[0])
}

func objectBody(s string) string {
	return s[1 : len(s)-1]
}

// urlToModulePath mirrors Python's: /web/static/src/a/b.js -> @web/a/b.
func urlToModulePath(url string) (string, error) {
	parts := strings.Split(url, "/")
	// parts[0] = "" for leading slash
	idx := -1
	for i, p := range parts {
		if p == "static" {
			idx = i
			break
		}
	}
	if idx < 2 || idx+1 >= len(parts) {
		return "", fmt.Errorf("cannot map %q to a module path", url)
	}
	mod := parts[idx-1]
	typ := parts[idx+1]
	rest := "/" + strings.Join(parts[idx+2:], "/")
	for _, suf := range []string{"/index.js", "/index"} {
		if strings.HasSuffix(rest, suf) {
			rest = strings.TrimSuffix(rest, suf)
			break
		}
	}
	rest = strings.TrimSuffix(rest, ".js")
	switch typ {
	case "src":
		return "@" + mod + rest, nil
	case "lib":
		return "@" + mod + "/../lib" + rest, nil
	case "tests":
		return "@" + mod + "/../tests" + rest, nil
	default:
		return "", fmt.Errorf("cannot map %q to a module path", url)
	}
}

func relativeToModulePath(url, pathRel string) string {
	urlSplit := strings.Split(url, "/")
	relSplit := strings.Split(pathRel, "/")
	nbBack := 1
	for _, v := range relSplit {
		if v == ".." {
			nbBack++
		}
	}
	var keep []string
	for _, v := range relSplit {
		if v != ".." && v != "." {
			keep = append(keep, v)
		}
	}
	end := len(urlSplit) - nbBack
	if end < 0 {
		end = 0
	}
	result := append(append([]string{}, urlSplit[:end]...), keep...)
	mp, err := urlToModulePath("/" + strings.Join(result, "/"))
	if err != nil {
		return pathRel
	}
	return mp
}

// isOdooModule mirrors Python's detection.
func isOdooModule(url, content string) bool {
	if m := reOdooModule.FindStringSubmatch(content); m != nil && m[1] == "ignore" {
		return false
	}
	parts := strings.Split(url, "/")
	addon := ""
	if len(parts) > 1 {
		addon = parts[1]
	}
	if strings.HasPrefix(url, "/"+addon+"/static/src") || strings.HasPrefix(url, "/"+addon+"/static/tests") {
		return true
	}
	return reOdooModule.MatchString(content)
}

func aliasFrom(content string) (alias string, hasDefaultFlag bool) {
	m := reOdooModule.FindStringSubmatch(content)
	if m == nil {
		return "", false
	}
	return m[2], m[3] != ""
}

// transpileJS converts one ESM odoo module to an odoo.define wrapper.
// url is the asset URL path like "/web/static/src/core/registry.js".
func transpileJS(url, content string) (string, error) {
	modulePath, err := urlToModulePath(url)
	if err != nil {
		return "", err
	}
	alias, aliasNoDefault := aliasFrom(content)
	deps := newOrderedSet()
	s := content

	// Legacy default import: const x = require("path")
	s = reLegacyDefaultImport.ReplaceAllString(s, "${1}const ${2} = require(${3})")
	// Basic named import
	s = reBasicImport.ReplaceAllStringFunc(s, func(m string) string {
		g := reBasicImport.FindStringSubmatch(m)
		return g[1] + "const " + strings.ReplaceAll(g[2], " as ", ": ") + " = require(" + g[3] + ")"
	})
	// Default + named
	s = reDefaultAndNamed.ReplaceAllStringFunc(s, func(m string) string {
		g := reDefaultAndNamed.FindStringSubmatch(m)
		path := g[4]
		inner := path[1 : len(path)-1]
		isLegacy := len(inner) > 0 && inner[0] != '@' && inner[0] != '.'
		named := strings.ReplaceAll(g[3], " as ", ": ")
		if isLegacy {
			return g[1] + "const " + g[2] + " = require(" + path + ");\n" +
				g[1] + "const " + named + " = " + g[2]
		}
		obj := "{ [Symbol.for(\"default\")]: " + g[2] + "," + named[1:]
		return g[1] + "const " + obj + " = require(" + path + ")"
	})
	// Default + star
	s = reDefaultAndStar.ReplaceAllStringFunc(s, func(m string) string {
		g := reDefaultAndStar.FindStringSubmatch(m)
		path := strings.TrimSpace(g[4])
		return g[1] + "const " + g[3] + " = require(" + path + ");\n" +
			g[1] + "const " + g[2] + " = " + g[3] + "[Symbol.for(\"default\")]"
	})
	// Default import
	s = reDefaultImport.ReplaceAllString(s, "${1}const ${2} = require(${3})[Symbol.for(\"default\")]")
	// Star import
	s = reStarImport.ReplaceAllString(s, "${1}const ${2} = require(${3})")
	// Unnamed (side-effect) import
	s = reUnnamedImport.ReplaceAllString(s, "${1}require(${2})")
	// Export ... from
	s = reExportFrom.ReplaceAllStringFunc(s, func(m string) string {
		g := reExportFrom.FindStringSubmatch(m)
		var cleanParts, procParts []string
		for _, v := range strings.Split(objectBody(g[2]), ",") {
			cleanParts = append(cleanParts, removeAs(v))
			procParts = append(procParts, convertAs(v))
		}
		return fmt.Sprintf("%s{const {%s} = require(%s);Object.assign(__exports, {%s})}",
			g[1], strings.Join(cleanParts, ","), g[3], strings.Join(procParts, ", "))
	})
	// Export * from
	s = reStarFrom.ReplaceAllString(s, "${1}Object.assign(__exports, require(${2}))")
	// Remove /index in require paths
	s = reIndexRequire.ReplaceAllStringFunc(s, func(m string) string {
		g := reIndexRequire.FindStringSubmatch(m)
		p := g[1]
		i := strings.LastIndex(p, "/index")
		return "require(" + p[:i] + p[len(p)-1:] + ")"
	})
	// Dynamic import adaptation: import(x) -> Promise.resolve(require(x))
	s = reDynamicImport.ReplaceAllStringFunc(s, func(m string) string {
		g := reDynamicImport.FindStringSubmatch(m)
		p := g[2]
		if strings.HasPrefix(p, ".") && strings.Contains(p, "/") {
			p = relativeToModulePath(url, p)
		}
		p = strings.TrimSuffix(p, "/index")
		p = strings.TrimSuffix(p, ".js")
		return "Promise.resolve(require(\"" + p + "\"))"
	})
	// Relative requires -> module paths; collect dependencies in order.
	{
		var paths []string
		for _, mm := range reRequireCall.FindAllStringSubmatch(s, -1) {
			paths = append(paths, mm[2])
		}
		seen := map[string]bool{}
		for _, p := range paths {
			modulePath2 := p
			if strings.HasPrefix(p, ".") && strings.Contains(p, "/") {
				modulePath2 = relativeToModulePath(url, p)
			}
			deps.add(modulePath2)
			if !seen[p] && modulePath2 != p {
				seen[p] = true
				s = strings.ReplaceAll(s, "require(\""+p+"\")", "require(\""+modulePath2+"\")")
				s = strings.ReplaceAll(s, "require('"+p+"')", "require(\""+modulePath2+"\")")
				s = strings.ReplaceAll(s, "require(`"+p+"`)", "require(\""+modulePath2+"\")")
			}
		}
	}
	// Exports
	s = reExportFunction.ReplaceAllString(s, "${1}__exports.${3} = ${3}; ${2} ${3}")
	s = reExportClass.ReplaceAllString(s, "${1}const ${3} = __exports.${3} = ${2} ${3}")
	s = reExportVar.ReplaceAllString(s, "${1}${2} ${3} = __exports.${3}")
	s = reExportObject.ReplaceAllStringFunc(s, func(m string) string {
		g := reExportObject.FindStringSubmatch(m)
		var parts []string
		for _, v := range strings.Split(objectBody(g[2]), ",") {
			if strings.TrimSpace(v) != "" {
				parts = append(parts, convertAs(v))
			}
		}
		return g[1] + "Object.assign(__exports, {" + strings.Join(parts, ", ") + "})"
	})
	s = reExportFunctionDef.ReplaceAllString(s, "${1}__exports[Symbol.for(\"default\")] = ${3}; ${2} ${3}")
	s = reExportClassDef.ReplaceAllString(s, "${1}const ${3} = __exports[Symbol.for(\"default\")] = ${2} ${3}")
	s = reExportVarDef.ReplaceAllString(s, "${1}${2} ${3} = __exports[Symbol.for(\"default\")]")
	s = reExportDefault.ReplaceAllString(s, "${1}__exports[Symbol.for(\"default\")] =")
	// _t gettext renaming (convert_t, ported faithfully): in the const
	// declaration importing _t from the translation module, rename the
	// _t binding to appTranslateFn (or __not_defined__ when appTranslateFn
	// is already imported) and append a local _t wrapper bound to the
	// file's own module name.
	if !strings.HasSuffix(url, ".test.js") {
		if loc := reGettextImport.FindStringIndex(s); loc != nil {
			replacement := "__not_defined__"
			if !reAppTranslateImport.MatchString(s) {
				replacement = "appTranslateFn"
			}
			segment := s[loc[0]:loc[1]]
			renamed := regexp.MustCompile(`\b_t\b`).ReplaceAllString(segment, replacement)
			modName := strings.TrimPrefix(strings.SplitN(modulePath, "/", 2)[0], "@")
			renamed += fmt.Sprintf("const _t = (str, ...args) => appTranslateFn(str, \"%s\", ...args);", modName)
			s = s[:loc[0]] + renamed + s[loc[1]:]
		}
	}

	var depList []string
	for _, d := range deps.list {
		depList = append(depList, fmt.Sprintf("%q", d))
	}
	out := fmt.Sprintf("odoo.define(%q, [%s], function (require) {\n'use strict';\nlet __exports = {};\n%s\nreturn __exports;\n});",
		modulePath, strings.Join(depList, ", "), s)
	if alias != "" {
		if aliasNoDefault {
			out += fmt.Sprintf("\nodoo.define(`%s`, ['%s'], function (require) {\nreturn require('%s');\n});\n", alias, modulePath, modulePath)
		} else {
			out += fmt.Sprintf("\nodoo.define(`%s`, ['%s'], function (require) {\nreturn require('%s')[Symbol.for(\"default\")];\n});\n", alias, modulePath, modulePath)
		}
	}
	return out, nil
}
