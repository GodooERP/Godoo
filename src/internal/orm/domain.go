package orm

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Domain engine: Odoo prefix domains with implicit AND between terms.
// Leaf operators: =, !=, <, <=, >, >=, in, not in, like, ilike, =like,
// =ilike, not like, not ilike, child_of. Dotted paths traverse
// many2one/one2many/many2many (any-match semantics).

type domainNode struct {
	op              string // "&", "|", "!", or "leaf"
	left, right     *domainNode
	field, operator string
	handler         any
}

func parseDomain(tokens []any) (*domainNode, error) {
	idx := 0
	var parseExpr func() (*domainNode, error)
	parseExpr = func() (*domainNode, error) {
		if idx >= len(tokens) {
			return nil, fmt.Errorf("unexpected end of domain")
		}
		tok := tokens[idx]
		idx++
		switch t := tok.(type) {
		case string:
			switch t {
			case "&", "|":
				l, err := parseExpr()
				if err != nil {
					return nil, err
				}
				r, err := parseExpr()
				if err != nil {
					return nil, err
				}
				return &domainNode{op: t, left: l, right: r}, nil
			case "!":
				child, err := parseExpr()
				if err != nil {
					return nil, err
				}
				return &domainNode{op: "!", left: child}, nil
			default:
				return nil, fmt.Errorf("unknown domain operator %q", t)
			}
		case []any:
			if len(t) != 3 {
				return nil, fmt.Errorf("domain leaf must have 3 items, got %v", t)
			}
			field, _ := t[0].(string)
			op, _ := t[1].(string)
			if field == "" || op == "" {
				return nil, fmt.Errorf("invalid domain leaf %v", t)
			}
			return &domainNode{op: "leaf", field: field, operator: op, handler: t[2]}, nil
		default:
			return nil, fmt.Errorf("invalid domain token %v (%T)", tok, tok)
		}
	}
	var root *domainNode
	for idx < len(tokens) {
		expr, err := parseExpr()
		if err != nil {
			return nil, err
		}
		if root == nil {
			root = expr
		} else {
			root = &domainNode{op: "&", left: root, right: expr}
		}
	}
	return root, nil
}

func (n *domainNode) eval(e *Env, model string, id int) bool {
	if n == nil {
		return true
	}
	switch n.op {
	case "&":
		return n.left.eval(e, model, id) && n.right.eval(e, model, id)
	case "|":
		return n.left.eval(e, model, id) || n.right.eval(e, model, id)
	case "!":
		return !n.left.eval(e, model, id)
	default:
		leafModel, leafID := model, id
		if acc, ok := e.resolveAccess(model, id, n.field); ok {
			leafModel, leafID = acc.Model, acc.ID
		}
		for _, v := range e.resolveValues(model, id, n.field) {
			if leafMatch(e, leafModel, leafID, n.field, v, n.operator, n.handler) {
				return true
			}
		}
		return false
	}
}

// resolveValues walks a dotted path; relational hops branch (any-match).
// The final segment returns raw stored values (many2one = id). Delegated
// proxy fields follow the delegate m2o link transparently.
func (e *Env) resolveValues(model string, id int, path string) []any {
	type pos struct {
		model string
		id    int
	}
	segs := strings.Split(path, ".")
	current := []pos{{model, id}}
	for i, seg := range segs {
		last := i == len(segs)-1
		var next []pos
		var values []any
		for _, cur := range current {
			if seg == "id" {
				if last {
					values = append(values, cur.id)
				}
				continue
			}
			m := e.Reg.Models[cur.model]
			if m == nil {
				if last {
					values = append(values, nil)
				}
				continue
			}
			acc, ok := e.resolveAccess(cur.model, cur.id, seg)
			if !ok {
				if last {
					values = append(values, nil)
				}
				continue
			}
			fd := acc.Def
			comodel, _ := fd.Attrs["comodel"].(string)
			switch {
			case last:
				values = append(values, e.Read(acc.Model, acc.ID, seg))
			case fd.Type == "many2one":
				if n, ok := ToInt(e.Read(acc.Model, acc.ID, seg)); ok {
					next = append(next, pos{comodel, n})
				}
			case fd.Type == "one2many":
				inverse, _ := fd.Attrs["inverse"].(string)
				for _, cid := range e.Search(comodel, inverse, acc.ID) {
					next = append(next, pos{comodel, cid})
				}
			case fd.Type == "many2many":
				for _, cid := range NormalizeIDs(e.Read(acc.Model, acc.ID, seg)) {
					next = append(next, pos{comodel, cid})
				}
			default:
				values = append(values, e.Read(acc.Model, acc.ID, seg))
			}
		}
		if last {
			return values
		}
		current = next
		if len(current) == 0 {
			return nil
		}
	}
	return nil
}

func isNumeric(v any) bool {
	switch v.(type) {
	case int, int64, float64, float32:
		return true
	default:
		return false
	}
}

func compareValues(a, b any) int {
	if isNumeric(a) && isNumeric(b) {
		fa, fb := ToFloat(a), ToFloat(b)
		switch {
		case fa < fb:
			return -1
		case fa > fb:
			return 1
		default:
			return 0
		}
	}
	sa, sb := fmt.Sprint(a), fmt.Sprint(b)
	// Odoo treats None/False uniformly-ish for equality; callers needing
	// that handle it in equality() below.
	switch {
	case sa < sb:
		return -1
	case sa > sb:
		return 1
	default:
		return 0
	}
}

func emptyish(v any) bool {
	if v == nil {
		return true
	}
	if b, ok := v.(bool); ok {
		return !b
	}
	if isNumeric(v) {
		return ToFloat(v) == 0
	}
	if s, ok := v.(string); ok {
		return s == ""
	}
	return false
}

func valuesEqual(a, b any) bool {
	// many2one expected as [id, display] or the id alone.
	if arr, ok := b.([]any); ok && len(arr) > 0 {
		b = arr[0]
	}
	if emptyish(b) || emptyish(a) {
		return emptyish(b) && emptyish(a)
	}
	return compareValues(a, b) == 0
}

func likeMatch(value, pattern string, caseInsensitive bool) bool {
	var sb strings.Builder
	sb.WriteString("(?s)^")
	if caseInsensitive {
		sb.WriteString("(?i)")
	}
	for _, r := range pattern {
		switch r {
		case '%':
			sb.WriteString(".*")
		case '_':
			sb.WriteString(".")
		default:
			sb.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	sb.WriteString("$")
	re, err := regexp.Compile(sb.String())
	if err != nil {
		return false
	}
	return re.MatchString(value)
}

func leafMatch(e *Env, model string, id int, field string, val any, op string, want any) bool {
	switch op {
	case "=":
		return valuesEqual(val, want)
	case "!=":
		return !valuesEqual(val, want)
	case "<":
		return compareValues(val, want) < 0
	case "<=":
		return compareValues(val, want) <= 0
	case ">":
		return compareValues(val, want) > 0
	case ">=":
		return compareValues(val, want) >= 0
	case "in", "not in":
		found := false
		if list, ok := want.([]any); ok {
			for _, x := range list {
				if valuesEqual(val, x) {
					found = true
					break
				}
			}
		}
		if op == "in" {
			return found
		}
		return !found
	case "like", "=like", "ilike", "=ilike", "not like", "not ilike":
		ci := strings.Contains(op, "ilike")
		neg := strings.HasPrefix(op, "not")
		matched := likeMatch(fmt.Sprint(val), fmt.Sprint(want), ci)
		if neg {
			return !matched
		}
		return matched
	case "child_of":
		return e.isChildOf(model, id, field, val, want)
	case "parent_of":
		// id is the parent; want identifies the child subtree root.
		target, _ := ToInt(want)
		// Walk down from the want record: is our id an ancestor?
		curModel, curID := model, target
		for depth := 0; curID != 0 && depth < 4096; depth++ {
			if curID == id {
				return true
			}
			if _, ok := e.Store.Get(curModel, curID); !ok {
				return false
			}
			parentFd := e.Reg.Models[curModel].Fields["parent_id"]
			if parentFd == nil {
				return false
			}
			nextID, ok2 := ToInt(e.Read(curModel, curID, "parent_id"))
			if !ok2 {
				return false
			}
			curID = nextID
		}
		return false
	default:
		return false
	}
}

// isChildOf walks parent_id links from the record's field value upward.
func (e *Env) isChildOf(model string, id int, field string, val, want any) bool {
	targets := map[int]bool{}
	switch t := want.(type) {
	case []any:
		for _, x := range t {
			if n, ok := ToInt(x); ok {
				targets[n] = true
			}
		}
	default:
		if n, ok := ToInt(want); ok {
			targets[n] = true
		}
	}
	// The child_of field is the many2one itself if it is a parent link,
	// else a parent_id on the field's comodel. Resolve generically: start
	// from the record's own id when field is "id"/parent_id-like, else
	// from the field value.
	cur, ok := ToInt(val)
	_ = id
	if !ok {
		return false
	}
	curModel := model
	if m := e.Reg.Models[model]; m != nil {
		if fd := m.Fields[field]; fd != nil {
			if co, _ := fd.Attrs["comodel"].(string); co != "" {
				curModel = co
			}
		}
	}
	for cur != 0 {
		if targets[cur] {
			return true
		}
		rec, exists := e.Store.Get(curModel, cur)
		if !exists {
			return false
		}
		if e.Reg.Models[curModel] == nil || e.Reg.Models[curModel].Fields["parent_id"] == nil {
			return false
		}
		next, ok := ToInt(rec["parent_id"])
		if !ok {
			return false
		}
		cur = next
	}
	return false
}

// SearchDomain returns ids matching a domain (prefix, implicit AND),
// in ascending id order.
func (e *Env) SearchDomain(model string, domain []any) ([]int, error) {
	if e.Reg.Models[model] == nil {
		return nil, fmt.Errorf("unknown model %q", model)
	}
	var node *domainNode
	if len(domain) > 0 {
		var err error
		node, err = parseDomain(domain)
		if err != nil {
			return nil, err
		}
	}
	var ids []int
	for _, id := range e.AllIDs(model) {
		if node.eval(e, model, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// OrderIDs sorts ids by an Odoo order string ("name desc, id").
func (e *Env) OrderIDs(model string, ids []int, order string) {
	if strings.TrimSpace(order) == "" {
		sort.Ints(ids)
		return
	}
	type term struct {
		field string
		desc  bool
	}
	var terms []term
	for _, part := range strings.Split(order, ",") {
		f := strings.Fields(strings.TrimSpace(part))
		if len(f) == 0 {
			continue
		}
		t := term{field: f[0]}
		if len(f) > 1 && strings.EqualFold(f[1], "desc") {
			t.desc = true
		}
		terms = append(terms, t)
	}
	valueOf := func(id int, field string) any {
		vals := e.resolveValues(model, id, field)
		if len(vals) == 0 {
			return nil
		}
		return vals[0]
	}
	sort.SliceStable(ids, func(i, j int) bool {
		for _, t := range terms {
			c := compareValues(valueOf(ids[i], t.field), valueOf(ids[j], t.field))
			if c != 0 {
				if t.desc {
					return c > 0
				}
				return c < 0
			}
		}
		return ids[i] < ids[j]
	})
}
