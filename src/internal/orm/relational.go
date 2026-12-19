package orm

import (
	"fmt"
	"sort"
)

// AllIDs returns all record ids of a model, ascending.
func (e *Env) AllIDs(model string) []int {
	ids := make([]int, 0)
	for id := range e.Store.All(model) {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}

// DisplayName returns the record's display name: its "name" field when
// present and non-empty, else Odoo's "model,id" fallback.
func (e *Env) DisplayName(model string, id int) string {
	if rec, ok := e.Store.Get(model, id); ok {
		if s, _ := rec["name"].(string); s != "" {
			return s
		}
		if s, _ := rec["display_name"].(string); s != "" {
			return s
		}
	}
	return fmt.Sprintf("%s,%d", model, id)
}

// NormalizeIDs converts a stored many2many value to a []int.
func NormalizeIDs(v any) []int {
	out := []int{}
	switch t := v.(type) {
	case []int:
		out = append(out, t...)
	case []any:
		for _, x := range t {
			if n, ok := ToInt(x); ok || ToFloat(x) != 0 {
				out = append(out, n)
			}
		}
	case int:
		out = append(out, t)
	case float64:
		out = append(out, int(t))
	}
	sort.Ints(out)
	return out
}

// FieldValue returns the API-visible value of one field:
// many2one -> [id, display] or false; one2many -> [ids]; many2many -> [ids];
// missing values -> false (Odoo's empty representation).
func (e *Env) FieldValue(model string, id int, field string) (any, error) {
	m := e.Reg.Models[model]
	if m == nil {
		return nil, fmt.Errorf("unknown model %q", model)
	}
	if field == "id" {
		return id, nil
	}
	fd, ok := m.Fields[field]
	if !ok {
		return nil, fmt.Errorf("%s has no field %q", model, field)
	}
	rec, exists := e.Store.Get(model, id)
	if !exists {
		return nil, fmt.Errorf("%s#%d does not exist", model, id)
	}
	raw, present := rec[field]
	switch fd.Type {
	case "many2one":
		idx, ok := ToInt(raw)
		if !present || idx == 0 || !ok {
			return false, nil
		}
		comodel, _ := fd.Attrs["comodel"].(string)
		return []any{idx, e.DisplayName(comodel, idx)}, nil
	case "one2many":
		comodel, _ := fd.Attrs["comodel"].(string)
		inverse, _ := fd.Attrs["inverse"].(string)
		ids := e.Search(comodel, inverse, id)
		if ids == nil {
			ids = []int{}
		}
		return ids, nil
	case "many2many":
		return NormalizeIDs(raw), nil
	default:
		if !present {
			return false, nil
		}
		return raw, nil
	}
}
