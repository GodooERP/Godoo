package webroutes

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"godoo/internal/orm"
)

// Minimal XML tree for view arch composition (ancestor chain + xpath
// extensions), mirroring Odoo's ir.ui.view combination at load/read time.

type xmlAttr struct{ Name, Value string }

type xmlNode struct {
	Name     string
	Attrs    []xmlAttr
	Children []*xmlNode
	Text     string
}

func (n *xmlNode) attr(name string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name == name {
			return a.Value, true
		}
	}
	return "", false
}

func (n *xmlNode) setAttr(name, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name == name {
			n.Attrs[i].Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, xmlAttr{name, value})
}

func (n *xmlNode) clone() *xmlNode {
	cp := &xmlNode{Name: n.Name, Attrs: append([]xmlAttr(nil), n.Attrs...), Text: n.Text}
	for _, c := range n.Children {
		cp.Children = append(cp.Children, c.clone())
	}
	return cp
}

func parseXMLFragment(s string) ([]*xmlNode, error) {
	dec := xml.NewDecoder(strings.NewReader(s))
	var roots []*xmlNode
	var stack []*xmlNode
	for {
		tok, err := dec.Token()
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			node := &xmlNode{Name: t.Name.Local}
			for _, a := range t.Attr {
				node.Attrs = append(node.Attrs, xmlAttr{a.Name.Local, a.Value})
			}
			if len(stack) == 0 {
				roots = append(roots, node)
			} else {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, node)
			}
			stack = append(stack, node)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text += string(t)
			}
		}
	}
	return roots, nil
}

func escapeXML(s string, attr bool) string {
	var b bytes.Buffer
	if attr {
		_ = xml.EscapeText(&b, []byte(s))
	} else {
		_ = xml.EscapeText(&b, []byte(s))
	}
	out := b.String()
	if attr {
		out = strings.ReplaceAll(out, `"`, "&quot;")
	}
	return out
}

func (n *xmlNode) serialize() string {
	var b strings.Builder
	b.WriteString("<" + n.Name)
	for _, a := range n.Attrs {
		b.WriteString(" " + a.Name + `="` + escapeXML(a.Value, true) + `"`)
	}
	text := strings.TrimSpace(n.Text)
	if len(n.Children) == 0 && text == "" {
		b.WriteString("/>")
		return b.String()
	}
	b.WriteString(">")
	if text != "" {
		b.WriteString(escapeXML(text, false))
	}
	for _, c := range n.Children {
		b.WriteString(c.serialize())
	}
	b.WriteString("</" + n.Name + ">")
	return b.String()
}

// --- xpath subset: //tag, //tag[@attr='v'], /a/b/tag steps, [n] predicates ---

type xpathStep struct {
	tag     string
	attr    string
	attrVal string
	hasAttr bool
	pos     int // 1-based among matching siblings/descendants, 0 = first
}

func parseStep(s string) xpathStep {
	st := xpathStep{pos: 1}
	if i := strings.Index(s, "["); i >= 0 {
		st.tag = s[:i]
		pred := strings.TrimSuffix(s[i+1:], "]")
		if strings.HasPrefix(pred, "@") {
			st.hasAttr = true
			kv := strings.SplitN(pred[1:], "=", 2)
			st.attr = kv[0]
			if len(kv) == 2 {
				st.attrVal = strings.Trim(strings.TrimSpace(kv[1]), `'"`)
			}
		} else if n, err := strconv.Atoi(strings.TrimSpace(pred)); err == nil {
			st.pos = n
		}
		return st
	}
	st.tag = s
	return st
}

func stepMatches(n *xmlNode, st xpathStep) bool {
	if st.tag != "" && st.tag != "*" && n.Name != st.tag {
		return false
	}
	if st.hasAttr {
		v, ok := n.attr(st.attr)
		if !ok {
			return false
		}
		if st.attrVal != "" && v != st.attrVal {
			return false
		}
	}
	return true
}

// findXPath locates (node, parent, indexInParent). Supports leading //
// (descendant) and /a/b child paths from the root element.
func findXPath(root *xmlNode, expr string) (*xmlNode, *xmlNode, int) {
	expr = strings.TrimSpace(expr)
	descendant := strings.HasPrefix(expr, "//")
	trimmed := strings.TrimPrefix(expr, "/")
	trimmed = strings.TrimPrefix(trimmed, "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) == 0 || parts[0] == "" {
		return nil, nil, -1
	}
	steps := make([]xpathStep, len(parts))
	for i, p := range parts {
		steps[i] = parseStep(p)
	}
	if descendant {
		// First step searches the whole tree (including root).
		found := findDescendant(root, steps[0], nil, -1)
		if found == nil {
			return nil, nil, -1
		}
		node, parent, idx := found.n, found.parent, found.idx
		steps = steps[1:]
		for _, st := range steps {
			n2, i2 := findChild(node, st)
			if n2 == nil {
				return nil, nil, -1
			}
			node, parent, idx = n2, node, i2
		}
		return node, parent, idx
	}
	// Absolute: first step must match root itself.
	if !stepMatches(root, steps[0]) {
		return nil, nil, -1
	}
	node := root
	var parent *xmlNode
	idx := -1
	for _, st := range steps[1:] {
		n2, i2 := findChild(node, st)
		if n2 == nil {
			return nil, nil, -1
		}
		node, parent, idx = n2, node, i2
	}
	return node, parent, idx
}

type foundNode struct {
	n      *xmlNode
	parent *xmlNode
	idx    int
}

func findDescendant(n *xmlNode, st xpathStep, parent *xmlNode, idx int) *foundNode {
	if stepMatches(n, st) {
		if st.pos <= 1 {
			return &foundNode{n, parent, idx}
		}
		// pos>1 on descendant axis: handled by caller simplicity (first).
		return &foundNode{n, parent, idx}
	}
	for i, c := range n.Children {
		if f := findDescendant(c, st, n, i); f != nil {
			return f
		}
	}
	return nil
}

func findChild(parent *xmlNode, st xpathStep) (*xmlNode, int) {
	count := 0
	for i, c := range parent.Children {
		if stepMatches(c, st) {
			count++
			if count == st.pos {
				return c, i
			}
		}
	}
	return nil, -1
}

// applyExtension applies one parsed extension arch (list of top-level
// nodes) to the composed root, Odoo-style.
func applyExtension(root *xmlNode, extNodes []*xmlNode) error {
	for _, ext := range extNodes {
		if ext.Name != "xpath" {
			return fmt.Errorf("view extension element <%s> is not <xpath>", ext.Name)
		}
		expr, _ := ext.attr("expr")
		position, _ := ext.attr("position")
		if position == "" {
			position = "append"
		}
		target, parent, idx := findXPath(root, expr)
		if target == nil {
			return fmt.Errorf("xpath %q did not match any node", expr)
		}
		var payload []*xmlNode
		for _, c := range ext.Children {
			payload = append(payload, c.clone())
		}
		switch position {
		case "append":
			target.Children = append(target.Children, payload...)
		case "prepend":
			target.Children = append(append([]*xmlNode{}, payload...), target.Children...)
		case "before", "after":
			if parent == nil {
				return fmt.Errorf("cannot insert %s the root element", position)
			}
			at := idx
			if position == "after" {
				at = idx + 1
			}
			merged := []*xmlNode{}
			merged = append(merged, parent.Children[:at]...)
			merged = append(merged, payload...)
			merged = append(merged, parent.Children[at:]...)
			parent.Children = merged
		case "replace":
			if parent == nil {
				return fmt.Errorf("cannot replace the root element")
			}
			merged := []*xmlNode{}
			merged = append(merged, parent.Children[:idx]...)
			merged = append(merged, payload...)
			merged = append(merged, parent.Children[idx+1:]...)
			parent.Children = merged
		case "attributes":
			for _, p := range payload {
				if p.Name != "attribute" {
					continue
				}
				aname, _ := p.attr("name")
				val := strings.TrimSpace(p.Text)
				if val == "" {
					target.Attrs = removeAttr(target.Attrs, aname)
				} else {
					target.setAttr(aname, val)
				}
			}
		default:
			return fmt.Errorf("unsupported xpath position %q", position)
		}
	}
	return nil
}

func removeAttr(attrs []xmlAttr, name string) []xmlAttr {
	out := attrs[:0]
	for _, a := range attrs {
		if a.Name != name {
			out = append(out, a)
		}
	}
	return out
}

type viewRequest struct {
	ID   int
	Type string
}

// collectArchModels gathers every model referenced by the composed
// archs (main model + relational comodels, recursing into embedded
// sub-archs), mirroring Python get_view's models aggregation. OWL's
// arch parsers (e.g. embedded lists) dereference models[comodel].fields.
func collectArchModels(env *orm.Env, model string, requests []viewRequest, views map[string]any) []string {
	set := map[string]bool{model: true}
	var walk func(node *xmlNode, current string)
	walk = func(node *xmlNode, current string) {
		m := env.Reg.Models[current]
		for _, child := range node.Children {
			if child.Name == "field" && m != nil {
				fname, _ := child.attr("name")
				if fd := m.Fields[fname]; fd != nil {
					if co, _ := fd.Attrs["comodel"].(string); co != "" &&
						(fd.Type == "many2one" || fd.Type == "one2many" || fd.Type == "many2many") {
						set[co] = true
						if len(child.Children) > 0 {
							walk(child, co)
							continue
						}
					}
				}
			}
			walk(child, current)
		}
	}
	for _, req := range requests {
		entry, ok := views[req.Type].(map[string]any)
		if !ok {
			continue
		}
		arch, _ := entry["arch"].(string)
		nodes, err := parseXMLFragment(arch)
		if err != nil {
			continue
		}
		for _, n := range nodes {
			walk(n, model)
		}
	}
	out := make([]string, 0, len(set))
	for name := range set {
		if env.Reg.Models[name] != nil {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// archRootType returns the root tag of an arch fragment (list/form/...).
func archRootType(arch string) string {
	nodes, err := parseXMLFragment(arch)
	if err != nil || len(nodes) == 0 {
		return ""
	}
	return nodes[0].Name
}

func fallbackArch(env *orm.Env, model, viewType string) string {
	m := env.Reg.Models[model]
	var fields []string
	for _, fn := range m.FieldOrder() {
		if fn == "password" {
			continue
		}
		fields = append(fields, fn)
	}
	root := viewType
	if root == "tree" {
		root = "list"
	}
	var b strings.Builder
	b.WriteString("<" + root + ">")
	for _, fn := range fields {
		b.WriteString(`<field name="` + fn + `"/>`)
	}
	b.WriteString("</" + root + ">")
	return b.String()
}

// getViews implements Odoo's get_views: ancestor chain composition with
// xpath extensions, tuple-arg shape in the transport layer.
func getViews(env *orm.Env, model string, requests []viewRequest, options map[string]any) (map[string]any, error) {
	m := env.Reg.Models[model]
	if m == nil {
		return nil, fmt.Errorf("unknown model %q", model)
	}
	type viewRec struct {
		id     int
		rec    orm.Attrs
		arch   string
		parent int
		prio   int
	}
	var all []viewRec
	for id, rec := range env.Store.All("ir.ui.view") {
		vm, _ := rec["model"].(string)
		if vm != model {
			continue
		}
		if active, isBool := rec["active"].(bool); isBool && !active {
			continue
		}
		arch, _ := rec["arch_base"].(string)
		inheritID, _ := orm.ToInt(rec["inherit_id"])
		prio, _ := orm.ToInt(rec["priority"])
		all = append(all, viewRec{id, rec, arch, inheritID, prio})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].prio != all[j].prio {
			return all[i].prio < all[j].prio
		}
		return all[i].id < all[j].id
	})

	views := map[string]any{}
	for _, req := range requests {
		wantType := req.Type
		if wantType == "tree" {
			wantType = "list"
		}
		var chosen *viewRec
		byID := map[int]*viewRec{}
		for i := range all {
			byID[all[i].id] = &all[i]
		}
		if req.ID > 0 {
			chosen = byID[req.ID]
		} else {
			for i := range all {
				if archRootType(all[i].arch) == wantType && all[i].parent == 0 {
					chosen = &all[i]
					break
				}
			}
		}
		if chosen == nil {
			views[req.Type] = map[string]any{
				"id": false, "arch": fallbackArch(env, model, wantType),
				"name": false, "model": model,
			}
			continue
		}
		// Composition: with no explicit view id, start from the base view
		// and apply every descendant extension in priority order (Odoo's
		// combined arch). With an explicit id, compose its ancestor chain.
		var chain []viewRec
		if req.ID > 0 {
			seen := map[int]bool{}
			for cur := chosen; cur != nil && !seen[cur.id]; {
				seen[cur.id] = true
				chain = append([]viewRec{*cur}, chain...)
				if cur.parent == 0 {
					break
				}
				cur = byID[cur.parent]
			}
		} else {
			chain = append(chain, *chosen)
			// Collect descendants (views inheriting, directly or
			// transitively, from any view already in the chain set).
			inChain := map[int]bool{chosen.id: true}
			var descendants []viewRec
			for _, v := range all {
				if v.id == chosen.id {
					continue
				}
				// Walk up: descendant iff an ancestor is the base (or
				// another descendant already collected in priority order).
				anc := v.parent
				for anc != 0 {
					if anc == chosen.id || inChain[anc] {
						descendants = append(descendants, v)
						inChain[v.id] = true
						break
					}
					p, ok := byID[anc]
					if !ok {
						break
					}
					anc = p.parent
				}
			}
			sort.Slice(descendants, func(i, j int) bool {
				if descendants[i].prio != descendants[j].prio {
					return descendants[i].prio < descendants[j].prio
				}
				return descendants[i].id < descendants[j].id
			})
			chain = append(chain, descendants...)
		}
		nodes, err := parseXMLFragment(chain[0].arch)
		if err != nil || len(nodes) != 1 {
			if err == nil {
				err = fmt.Errorf("view %d arch is not a single root element", chain[0].id)
			}
			return nil, err
		}
		root := nodes[0]
		for _, ext := range chain[1:] {
			extNodes, err := parseXMLFragment(ext.arch)
			if err != nil {
				return nil, fmt.Errorf("view %d: %w", ext.id, err)
			}
			if err := applyExtension(root, extNodes); err != nil {
				return nil, fmt.Errorf("view %d: %w", ext.id, err)
			}
		}
		name, _ := chosen.rec["name"].(string)
		views[req.Type] = map[string]any{
			"id": chosen.id, "arch": root.serialize(), "name": name, "model": model,
		}
	}
	if toolbar, _ := options["toolbar"].(bool); toolbar {
		for _, v := range views {
			v.(map[string]any)["toolbar"] = map[string]any{}
		}
	}
	if loadFilters, _ := options["load_filters"].(bool); loadFilters {
		if searchView, ok := views["search"].(map[string]any); ok {
			searchView["filters"] = []any{}
		}
	}
	modelsOut := map[string]any{}
	for _, mName := range collectArchModels(env, model, requests, views) {
		modelsOut[mName] = map[string]any{"fields": fieldsGet(env.Reg, mName)}
	}
	return map[string]any{
		"views":  views,
		"models": modelsOut,
	}, nil
}
