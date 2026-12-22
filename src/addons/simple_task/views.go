package simpletask

import (
	"bytes"
	"embed"
	"encoding/xml"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"godoo/internal/orm"
)

//go:embed views/simple_task_views.xml data/demo_data.xml
var seedFS embed.FS

const (
	viewsPath = "views/simple_task_views.xml"
	demoPath  = "data/demo_data.xml"
)

// --- minimal XML tree (arch re-serialization for arch_base storage) ---

type xmlAttr struct{ Name, Value string }

type xmlNode struct {
	Name     string
	Attrs    []xmlAttr
	Children []*xmlNode
	Text     string
}

func (n *xmlNode) attr(name string) string {
	for _, a := range n.Attrs {
		if a.Name == name {
			return a.Value
		}
	}
	return ""
}

func parseXML(content string) (*xmlNode, error) {
	dec := xml.NewDecoder(strings.NewReader(content))
	root := &xmlNode{Name: "#root"}
	stack := []*xmlNode{root}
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
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, node)
			stack = append(stack, node)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			stack[len(stack)-1].Text += string(t)
		}
	}
	return root, nil
}

func (n *xmlNode) serialize() string {
	var b strings.Builder
	b.WriteString("<" + n.Name)
	for _, a := range n.Attrs {
		var buf bytes.Buffer
		_ = xml.EscapeText(&buf, []byte(a.Value))
		b.WriteString(" " + a.Name + `="` + strings.ReplaceAll(buf.String(), `"`, "&quot;") + `"`)
	}
	text := strings.TrimSpace(n.Text)
	if len(n.Children) == 0 && text == "" {
		b.WriteString("/>")
		return b.String()
	}
	b.WriteString(">")
	if text != "" {
		var buf bytes.Buffer
		_ = xml.EscapeText(&buf, []byte(text))
		b.WriteString(buf.String())
	}
	for _, c := range n.Children {
		b.WriteString(c.serialize())
	}
	b.WriteString("</" + n.Name + ">")
	return b.String()
}

// --- record seeding ---
//
// Seed records are identified through ir.model.data (external IDs
// "simple_task.<record id>"); ref=/eval ref() resolve through the same
// table. Records flagged noupdate keep user edits across reboots; the
// others are updated from XML on each seed (Odoo module-upgrade shape).

const moduleName = "simple_task"

type xmlField struct {
	name  string
	ref   string
	eval  string
	typ   string
	text  string
	inner string // serialized children (arch/html fields)
}

type xmlRecord struct {
	id       string
	model    string
	noupdate bool
	fields   []xmlField
}

type xmlMenu struct {
	id, name, parent, action string
	sequence                 int
	noupdate                 bool
}

func isTruthy(s string) bool {
	return s == "1" || strings.EqualFold(s, "true")
}

func parseRecords(root *xmlNode) (records []xmlRecord, menus []xmlMenu) {
	// The document element carries the file-wide noupdate flag.
	doc := root
	if len(root.Children) == 1 && root.Children[0].Name == "odoo" {
		doc = root.Children[0]
	}
	defaultNoUpdate := isTruthy(doc.attr("noupdate"))
	noupdateOf := func(n *xmlNode) bool {
		if v := n.attr("noupdate"); v != "" {
			return isTruthy(v)
		}
		return defaultNoUpdate
	}
	var walk func(n *xmlNode)
	walk = func(n *xmlNode) {
		for _, c := range n.Children {
			switch c.Name {
			case "record":
				rec := xmlRecord{id: c.attr("id"), model: c.attr("model"), noupdate: noupdateOf(c)}
				for _, f := range c.Children {
					if f.Name != "field" {
						continue
					}
					xf := xmlField{name: f.attr("name"), ref: f.attr("ref"), eval: f.attr("eval"), typ: f.attr("type"), text: strings.TrimSpace(f.Text)}
					var inner strings.Builder
					for _, ch := range f.Children {
						inner.WriteString(ch.serialize())
					}
					xf.inner = inner.String()
					rec.fields = append(rec.fields, xf)
				}
				records = append(records, rec)
			case "menuitem":
				seq, _ := strconv.Atoi(c.attr("sequence"))
				menus = append(menus, xmlMenu{
					id: c.attr("id"), name: c.attr("name"), parent: c.attr("parent"),
					action: c.attr("action"), sequence: seq, noupdate: noupdateOf(c),
				})
			default:
				walk(c)
			}
		}
	}
	walk(doc)
	return records, menus
}

// Seed installs view/menu/action records and demo data at boot, binding
// each record to simple_task.<id> in ir.model.data. Idempotent: existing
// records are reused by xmlid (or legacy natural key) and only updated when
// not flagged noupdate.
func Seed(env *orm.Env) error {
	for _, path := range []string{viewsPath, demoPath} {
		content, err := seedFS.ReadFile(path)
		if err != nil {
			return err
		}
		root, err := parseXML(string(content))
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		records, menus := parseRecords(root)
		for _, rec := range records {
			if err := seedRecord(env, rec); err != nil {
				return err
			}
		}
		for _, menu := range menus {
			if err := seedMenu(env, menu); err != nil {
				return err
			}
		}
		if err := env.Flush(); err != nil {
			return err
		}
	}
	return nil
}

// resolveRef resolves an XML ref: "module.name" through ir.model.data, or a
// bare record id relative to this module's xmlids.
func resolveRef(env *orm.Env, ref string) (int, error) {
	full := ref
	if !strings.Contains(ref, ".") {
		full = moduleName + "." + ref
	}
	_, id, err := env.Ref(full)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// xmlidTarget returns the existing record currently bound to full, its
// noupdate flag, and whether a usable binding exists.
func xmlidTarget(env *orm.Env, full string) (int, bool, bool) {
	row, ok := env.LookupXMLID(full)
	if !ok {
		return 0, false, false
	}
	if _, exists := env.Store.Get(row.Model, row.ResID); !exists {
		return 0, false, false
	}
	return row.ResID, row.NoUpdate, true
}

// bindXMLID registers moduleName.<name> for the record; failing to bind is
// a seed error (the record would lose its identity/ownership).
func bindXMLID(env *orm.Env, name, model string, id int, noupdate bool) error {
	if err := env.SetXMLID(moduleName, name, model, id, noupdate); err != nil {
		return fmt.Errorf("seed %s: bind xmlid: %w", name, err)
	}
	return nil
}

// unownedChildren returns, in id order, the records of comodel referencing
// parentID through inverse that have no ir.model.data identifier yet.
func unownedChildren(env *orm.Env, comodel, inverse string, parentID int) []int {
	ids := env.Store.Search(comodel, inverse, parentID)
	sort.Ints(ids)
	out := ids[:0]
	for _, cid := range ids {
		if _, ok := env.XMLIDFor(comodel, cid); ok {
			continue
		}
		out = append(out, cid)
	}
	return out
}

// naturalKeyID finds an existing record by the model's natural key.
func naturalKeyID(env *orm.Env, model string, vals orm.Attrs) int {
	m := env.Reg.Models[model]
	if m == nil {
		return 0
	}
	keyFields := []string{"name", "login"}
	if model == "ir.actions.act_window" {
		keyFields = []string{"name"}
	}
	for _, kf := range keyFields {
		want, ok := vals[kf]
		if !ok {
			continue
		}
		for _, id := range env.Store.Search(model, kf, want) {
			rec, _ := env.Store.Get(model, id)
			match := true
			// act_window disambiguated by res_model too.
			if model == "ir.actions.act_window" {
				if rec["res_model"] != vals["res_model"] {
					match = false
				}
			}
			if model == "ir.ui.view" {
				if rec["model"] != vals["model"] {
					match = false
				}
			}
			if match {
				return id
			}
		}
	}
	return 0
}

func convertFieldValue(env *orm.Env, model string, fd *orm.Field, xf xmlField) (any, error) {
	if xf.ref != "" {
		return resolveRef(env, xf.ref)
	}
	text := xf.text
	switch fd.Type {
	case "integer":
		n, err := strconv.Atoi(text)
		if err != nil {
			return nil, fmt.Errorf("field %s: bad integer %q", fd.Name, text)
		}
		return n, nil
	case "float", "monetary":
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, fmt.Errorf("field %s: bad float %q", fd.Name, text)
		}
		return f, nil
	case "boolean":
		return text == "1" || strings.EqualFold(text, "true"), nil
	default:
		if xf.inner != "" && (fd.Type == "text" || fd.Type == "char") {
			return xf.inner, nil
		}
		return text, nil
	}
}

func seedRecord(env *orm.Env, rec xmlRecord) error {
	m := env.Reg.Models[rec.model]
	if m == nil {
		return fmt.Errorf("seed %s: unknown model %q", rec.id, rec.model)
	}
	vals := orm.Attrs{}
	type evalField struct {
		fd  *orm.Field
		xf  xmlField
		cmd any
	}
	var evalFields []evalField
	for _, xf := range rec.fields {
		fieldName := xf.name
		if rec.model == "ir.ui.view" && fieldName == "arch" {
			vals["arch_base"] = xf.inner
			continue
		}
		fd := m.Fields[fieldName]
		if fd == nil {
			return fmt.Errorf("seed %s: %s has no field %q", rec.id, rec.model, fieldName)
		}
		if xf.eval != "" {
			parsed, err := parseEvalLiteral(xf.eval, env)
			if err != nil {
				return fmt.Errorf("seed %s field %s: %w", rec.id, fieldName, err)
			}
			evalFields = append(evalFields, evalField{fd, xf, parsed})
			continue
		}
		v, err := convertFieldValue(env, rec.model, fd, xf)
		if err != nil {
			return fmt.Errorf("seed %s: %w", rec.id, err)
		}
		vals[fieldName] = v
	}

	full := moduleName + "." + rec.id
	if id, storedNoUpdate, found := xmlidTarget(env, full); found {
		noUpdate := storedNoUpdate || rec.noupdate
		if !noUpdate {
			if len(vals) > 0 {
				if err := env.Write(rec.model, []int{id}, vals); err != nil {
					return fmt.Errorf("seed %s (%s): %w", rec.id, rec.model, err)
				}
			}
			for _, ef := range evalFields {
				// many2many commands (4/6) replace/link idempotently.
				if ef.fd.Type != "many2many" {
					continue
				}
				if err := applyEvalCommands(env, rec.model, id, ef.fd, ef.cmd, rec.id, false, noUpdate); err != nil {
					return fmt.Errorf("seed %s field %s: %w", rec.id, ef.fd.Name, err)
				}
			}
		}
		// one2many create commands (0) run idempotently: existing children
		// are resolved/adopted through their derived xmlids and bound to the
		// module, but missing children are never recreated on refresh.
		for _, ef := range evalFields {
			if ef.fd.Type != "one2many" {
				continue
			}
			if err := applyEvalCommands(env, rec.model, id, ef.fd, ef.cmd, rec.id, false, noUpdate); err != nil {
				return fmt.Errorf("seed %s field %s: %w", rec.id, ef.fd.Name, err)
			}
		}
		return bindXMLID(env, rec.id, rec.model, id, noUpdate)
	}

	// Legacy adoption: databases seeded before ir.model.data have the
	// records but no external IDs yet.
	if existing := naturalKeyID(env, rec.model, vals); existing != 0 {
		if err := bindXMLID(env, rec.id, rec.model, existing, rec.noupdate); err != nil {
			return err
		}
		for _, ef := range evalFields {
			if ef.fd.Type != "one2many" {
				continue
			}
			if err := applyEvalCommands(env, rec.model, existing, ef.fd, ef.cmd, rec.id, false, rec.noupdate); err != nil {
				return fmt.Errorf("seed %s field %s: %w", rec.id, ef.fd.Name, err)
			}
		}
		return nil
	}
	id, err := env.Create(rec.model, vals)
	if err != nil {
		return fmt.Errorf("seed %s (%s): %w", rec.id, rec.model, err)
	}
	for _, ef := range evalFields {
		if err := applyEvalCommands(env, rec.model, id, ef.fd, ef.cmd, rec.id, true, rec.noupdate); err != nil {
			return fmt.Errorf("seed %s field %s: %w", rec.id, ef.fd.Name, err)
		}
	}
	return bindXMLID(env, rec.id, rec.model, id, rec.noupdate)
}

func seedMenu(env *orm.Env, menu xmlMenu) error {
	parentID := 0
	if menu.parent != "" {
		var err error
		parentID, err = resolveRef(env, menu.parent)
		if err != nil {
			return fmt.Errorf("menu %s: parent ref %q: %w", menu.id, menu.parent, err)
		}
	}
	actionStr := ""
	if menu.action != "" {
		aid, err := resolveRef(env, menu.action)
		if err != nil {
			return fmt.Errorf("menu %s: action ref %q: %w", menu.id, menu.action, err)
		}
		actionStr = fmt.Sprintf("ir.actions.act_window,%d", aid)
	}
	vals := orm.Attrs{"name": menu.name, "sequence": menu.sequence}
	if parentID != 0 {
		vals["parent_id"] = parentID
	}
	if actionStr != "" {
		vals["action"] = actionStr
	}
	if id, storedNoUpdate, found := xmlidTarget(env, moduleName+"."+menu.id); found {
		noUpdate := storedNoUpdate || menu.noupdate
		if !noUpdate {
			if err := env.Write("ir.ui.menu", []int{id}, vals); err != nil {
				return fmt.Errorf("seed menu %s: %w", menu.id, err)
			}
		}
		return bindXMLID(env, menu.id, "ir.ui.menu", id, noUpdate)
	}
	for _, id := range env.Store.Search("ir.ui.menu", "name", menu.name) {
		rec, _ := env.Store.Get("ir.ui.menu", id)
		pid, _ := orm.ToInt(rec["parent_id"])
		if pid == parentID {
			return bindXMLID(env, menu.id, "ir.ui.menu", id, menu.noupdate)
		}
	}
	id, err := env.Create("ir.ui.menu", vals)
	if err != nil {
		return fmt.Errorf("seed menu %s: %w", menu.id, err)
	}
	return bindXMLID(env, menu.id, "ir.ui.menu", id, menu.noupdate)
}

// --- restricted eval literal parser for demo data ---
// Supports only: lists/tuples, dicts with string keys and scalar values,
// numbers, strings, and ref('xmlid') calls. Anything else is an error.
// This is NOT Python evaluation: no operators, calls (except ref), names.

type refID string

type evalParser struct {
	s   string
	pos int
}

func parseEvalLiteral(expr string, env *orm.Env) (any, error) {
	p := &evalParser{s: expr}
	v, err := p.parseValue(env)
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos != len(p.s) {
		return nil, fmt.Errorf("trailing characters in eval %q", expr)
	}
	return v, nil
}

func (p *evalParser) skipWS() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t' || p.s[p.pos] == '\n') {
		p.pos++
	}
}

func (p *evalParser) parseValue(env *orm.Env) (any, error) {
	p.skipWS()
	if p.pos >= len(p.s) {
		return nil, fmt.Errorf("unexpected end of eval")
	}
	switch c := p.s[p.pos]; {
	case c == '[' || c == '(':
		closeCh := byte(']')
		if c == '(' {
			closeCh = ')'
		}
		p.pos++
		var elems []any
		for {
			p.skipWS()
			if p.pos < len(p.s) && p.s[p.pos] == closeCh {
				p.pos++
				return elems, nil
			}
			v, err := p.parseValue(env)
			if err != nil {
				return nil, err
			}
			elems = append(elems, v)
			p.skipWS()
			if p.pos < len(p.s) && p.s[p.pos] == ',' {
				p.pos++
				continue
			}
			if p.pos < len(p.s) && p.s[p.pos] == closeCh {
				p.pos++
				return elems, nil
			}
			return nil, fmt.Errorf("expected ',' or %q in eval at %d", closeCh, p.pos)
		}
	case c == '{':
		p.pos++
		out := map[string]any{}
		for {
			p.skipWS()
			if p.pos < len(p.s) && p.s[p.pos] == '}' {
				p.pos++
				return out, nil
			}
			kv, err := p.parseValue(env)
			if err != nil {
				return nil, err
			}
			key, ok := kv.(string)
			if !ok {
				return nil, fmt.Errorf("dict key must be a string in eval")
			}
			p.skipWS()
			if p.pos >= len(p.s) || p.s[p.pos] != ':' {
				return nil, fmt.Errorf("expected ':' in eval dict")
			}
			p.pos++
			vv, err := p.parseValue(env)
			if err != nil {
				return nil, err
			}
			out[key] = vv
			p.skipWS()
			if p.pos < len(p.s) && p.s[p.pos] == ',' {
				p.pos++
				continue
			}
			if p.pos < len(p.s) && p.s[p.pos] == '}' {
				p.pos++
				return out, nil
			}
			return nil, fmt.Errorf("expected ',' or '}' in eval dict")
		}
	case c == '\'' || c == '"':
		return p.parseString()
	case c == '-' || (c >= '0' && c <= '9'):
		return p.parseNumber()
	default:
		// identifier: only ref('...') is supported
		start := p.pos
		for p.pos < len(p.s) && (p.s[p.pos] == '_' || p.s[p.pos] == '.' ||
			(p.s[p.pos] >= 'a' && p.s[p.pos] <= 'z') || (p.s[p.pos] >= 'A' && p.s[p.pos] <= 'Z')) {
			p.pos++
		}
		ident := p.s[start:p.pos]
		if ident != "ref" {
			return nil, fmt.Errorf("unsupported name %q in eval (only ref() is allowed)", ident)
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != '(' {
			return nil, fmt.Errorf("expected '(' after ref in eval")
		}
		p.pos++
		sv, err := p.parseValue(env)
		if err != nil {
			return nil, err
		}
		str, ok := sv.(string)
		if !ok {
			return nil, fmt.Errorf("ref() argument must be a string")
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ')' {
			return nil, fmt.Errorf("expected ')' after ref() argument")
		}
		p.pos++
		id, err := resolveRef(env, str)
		if err != nil {
			return nil, err
		}
		return refID(fmt.Sprint(id)), nil
	}
}

func (p *evalParser) parseString() (any, error) {
	quote := p.s[p.pos]
	p.pos++
	var sb strings.Builder
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		if c == '\\' && p.pos+1 < len(p.s) {
			p.pos++
			sb.WriteByte(p.s[p.pos])
			p.pos++
			continue
		}
		if c == quote {
			p.pos++
			return sb.String(), nil
		}
		sb.WriteByte(c)
		p.pos++
	}
	return nil, fmt.Errorf("unterminated string in eval")
}

func (p *evalParser) parseNumber() (any, error) {
	start := p.pos
	for p.pos < len(p.s) && (p.s[p.pos] == '-' || p.s[p.pos] == '.' ||
		(p.s[p.pos] >= '0' && p.s[p.pos] <= '9')) {
		p.pos++
	}
	text := p.s[start:p.pos]
	if strings.Contains(text, ".") {
		f, err := strconv.ParseFloat(text, 64)
		return f, err
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return nil, fmt.Errorf("bad number %q in eval", text)
	}
	return n, nil
}

// applyEvalCommands applies a parsed eval command list to one record.
// owner is the seed record id of the parent, used to derive stable xmlids
// for children created by one2many commands so uninstall cleans them up.
// For one2many, createMissing controls whether absent command children are
// created (only on first seed of the parent); existing unowned children
// (databases seeded before child ownership existed) are adopted by order.
func applyEvalCommands(env *orm.Env, model string, id int, fd *orm.Field, cmd any, owner string, createMissing, noUpdate bool) error {
	cmds, ok := cmd.([]any)
	if !ok {
		return fmt.Errorf("eval for field %s must be a command list", fd.Name)
	}
	comodel, _ := fd.Attrs["comodel"].(string)
	var resolveVal func(any) any
	resolveVal = func(v any) any {
		if r, ok := v.(refID); ok {
			rid, _ := strconv.Atoi(string(r))
			return rid
		}
		if m, ok := v.(map[string]any); ok {
			out := make(map[string]any, len(m))
			for k, x := range m {
				out[k] = resolveVal(x)
			}
			return out
		}
		return v
	}
	switch fd.Type {
	case "many2many":
		list := []int{}
		for _, c := range cmds {
			tuple, ok := c.([]any)
			if !ok || len(tuple) < 1 {
				return fmt.Errorf("bad many2many command %v", c)
			}
			switch int(orm.ToFloat(tuple[0])) {
			case 4:
				if len(tuple) < 2 {
					return fmt.Errorf("link command needs a record id")
				}
				rid, _ := strconv.Atoi(string(tuple[1].(refID)))
				list = append(list, rid)
			case 6:
				if len(tuple) < 3 {
					return fmt.Errorf("set command needs an id list")
				}
				list = []int{}
				if arr, ok := tuple[2].([]any); ok {
					for _, x := range arr {
						rid, _ := strconv.Atoi(string(x.(refID)))
						list = append(list, rid)
					}
				}
			default:
				return fmt.Errorf("unsupported many2many eval command %v (only 4 and 6)", tuple[0])
			}
		}
		sort.Ints(list)
		return env.Write(model, []int{id}, orm.Attrs{fd.Name: list})
	case "one2many":
		inverse, _ := fd.Attrs["inverse"].(string)
		unowned := unownedChildren(env, comodel, inverse, id)
		for idx, c := range cmds {
			tuple, ok := c.([]any)
			if !ok || len(tuple) < 3 {
				return fmt.Errorf("bad one2many command %v", c)
			}
			if int(orm.ToFloat(tuple[0])) != 0 {
				return fmt.Errorf("unsupported one2many eval command %v (only create=0)", tuple[0])
			}
			dict, ok := tuple[2].(map[string]any)
			if !ok {
				return fmt.Errorf("one2many create command needs a dict")
			}
			childName := fmt.Sprintf("%s_%s_%d", owner, fd.Name, idx)
			if _, _, found := xmlidTarget(env, moduleName+"."+childName); found {
				continue
			}
			vals := orm.Attrs{inverse: id}
			for k, v := range dict {
				vals[k] = resolveVal(v)
			}
			if len(unowned) > 0 {
				cid := unowned[0]
				unowned = unowned[1:]
				if err := bindXMLID(env, childName, comodel, cid, noUpdate); err != nil {
					return err
				}
				continue
			}
			if !createMissing {
				continue
			}
			cid, err := env.Create(comodel, vals)
			if err != nil {
				return err
			}
			if err := bindXMLID(env, childName, comodel, cid, noUpdate); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("eval not supported for field type %q", fd.Type)
	}
}
