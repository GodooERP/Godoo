package orm

// Odoo `_inherits` delegation inheritance: a required many2one delegate
// field, local field declarations win, proxy fields are metadata-only copies
// whose compute/default/depends are cleared, and the delegation graph is
// rejected on cycles.
//
// A host model declares Delegates{"res.partner": "partner_id"}. The host
// stores only partner_id; every field of res.partner that the host does not
// itself declare becomes a proxy Field (DelegatedFrom/DelegatedField set) on
// the host. Reads, writes, creates, searches, domains and computed
// dependency triggers follow the m2o link to the delegate record.

import (
	"fmt"
	"sort"
	"strings"
)

// Delegation is one `_inherits` entry on a composed model.
type Delegation struct {
	Model string // delegated (parent) model
	Field string // many2one field on the host model pointing at Model
}

// Delegations returns the model's `_inherits` map (delegate model -> m2o field).
func (m *Model) Delegations() map[string]string {
	out := make(map[string]string, len(m.delegates))
	for _, d := range m.delegates {
		out[d.Model] = d.Field
	}
	return out
}

// isMagicField reports fields that are never copied as delegate proxies:
// id is virtual and audit fields belong to the host record itself.
func isMagicField(name string) bool {
	switch name {
	case "id", "create_uid", "write_uid", "create_date", "write_date":
		return true
	}
	return false
}

// installDelegates registers ModelDef.Delegates on m: validate or create the
// delegate m2o field, record the link, and copy the delegate's current fields
// as proxies. Newly declared delegates must use a required many2one with
// ondelete cascade or restrict (mirrors Odoo's _check_inherits).
func (r *Registry) installDelegates(m *Model, delegates map[string]string) error {
	if len(delegates) == 0 {
		return nil
	}
	models := make([]string, 0, len(delegates))
	for dm := range delegates {
		models = append(models, dm)
	}
	sort.Strings(models)
	for _, delModel := range models {
		m2o := delegates[delModel]
		if delModel == "" || m2o == "" {
			return fmt.Errorf("model %q: invalid delegate entry %q -> %q", m.Name, delModel, m2o)
		}
		parent := r.Models[delModel]
		if parent == nil {
			return fmt.Errorf("model %q delegates unknown model %q", m.Name, delModel)
		}
		// Duplicate declaration of the same parent must agree.
		for _, d := range m.delegates {
			if d.Model == delModel {
				if d.Field != m2o {
					return fmt.Errorf("model %q delegates %q through both %q and %q",
						m.Name, delModel, d.Field, m2o)
				}
				goto copyFields
			}
		}
		{
			fd := m.Fields[m2o]
			if fd == nil {
				// Auto-create Odoo's implicit delegation link field.
				m.mergeFieldDefinition(m.Mods[len(m.Mods)-1], FieldDef{
					Name: m2o, Type: "many2one",
					Attrs: Attrs{"comodel": delModel, "required": true, "ondelete": "cascade"},
				})
			} else {
				if fd.Type != "many2one" {
					return fmt.Errorf("model %q: delegation field %q must be many2one, got %q", m.Name, m2o, fd.Type)
				}
				if co, _ := fd.Attrs["comodel"].(string); co != delModel {
					return fmt.Errorf("model %q: delegation field %q must point at %q, got %q", m.Name, m2o, delModel, co)
				}
				if req, _ := fd.Attrs["required"].(bool); !req {
					return fmt.Errorf("model %q: delegation field %q must be required", m.Name, m2o)
				}
				if od, _ := fd.Attrs["ondelete"].(string); od != "cascade" && od != "restrict" {
					return fmt.Errorf("model %q: delegation field %q must use ondelete cascade or restrict", m.Name, m2o)
				}
			}
			m.delegates = append(m.delegates, Delegation{Model: delModel, Field: m2o})
		}
	copyFields:
		r.addDelegatedFields(m, delModel, m2o)
	}
	return nil
}

// addDelegatedFields copies the delegate model's fields as proxy fields on m,
// skipping names m already declares (local declarations win). Proxy fields
// are not stored/computed on m: compute/depends/default/store/tracking are
// cleared so the engine never runs them against host records, while the
// delegate record keeps the real behaviour.
func (r *Registry) addDelegatedFields(m *Model, delModel, m2o string) bool {
	parent := r.Models[delModel]
	if parent == nil {
		return false
	}
	changed := false
	for _, fn := range parent.order {
		if isMagicField(fn) {
			continue
		}
		if _, exists := m.Fields[fn]; exists {
			continue
		}
		pf := parent.Fields[fn]
		attrs := Attrs{}
		for k, v := range pf.Attrs {
			attrs[k] = v
		}
		delete(attrs, "compute")
		delete(attrs, "depends")
		delete(attrs, "default")
		delete(attrs, "store")
		delete(attrs, "tracking")
		m.Fields[fn] = &Field{
			Name: fn, Type: pf.Type, Attrs: attrs,
			Touched:       append([]string(nil), pf.Touched...),
			DelegatedFrom: delModel, DelegatedField: m2o,
		}
		m.order = append(m.order, fn)
		changed = true
	}
	return changed
}

// expandAllDelegatedFields propagates fields added to a delegate model by a
// later module (e.g. res.partner extended by sale) onto existing hosts,
// iterating to a fixpoint so delegated chains settle regardless of module
// order.
func (r *Registry) expandAllDelegatedFields() {
	for round := 0; round < len(r.Models)+1; round++ {
		changed := false
		for _, name := range r.sortedModelNames() {
			m := r.Models[name]
			seen := map[string]bool{}
			for _, d := range m.delegates {
				key := d.Model + "|" + d.Field
				if seen[key] {
					continue
				}
				seen[key] = true
				if r.addDelegatedFields(m, d.Model, d.Field) {
					changed = true
				}
			}
		}
		if !changed {
			return
		}
	}
}

// validateDelegationCycles rejects cyclic `_inherits` graphs (A delegates B
// delegates A), which can only appear when modules redeclare delegations.
func (r *Registry) validateDelegationCycles() error {
	state := map[string]int{} // 1 = visiting, 2 = done
	var stack []string
	var visit func(name string) error
	visit = func(name string) error {
		switch state[name] {
		case 2:
			return nil
		case 1:
			cycle := append(append([]string(nil), stack...), name)
			return fmt.Errorf("delegation cycle: %s", strings.Join(cycle, " -> "))
		}
		state[name] = 1
		stack = append(stack, name)
		if m := r.Models[name]; m != nil {
			for _, d := range m.delegates {
				if err := visit(d.Model); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = 2
		return nil
	}
	for _, name := range r.sortedModelNames() {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

// expandDependencyPath converts a declared depends path into the physical
// path of stored fields: each delegated segment is prefixed with the host's
// delegate m2o hop until the field is owned by a concrete model. Example:
// res.users depends "name" with Delegates{res.partner: partner_id} expands
// to ["partner_id", "name"].
func (r *Registry) expandDependencyPath(m *Model, fieldName, dep string) ([]string, error) {
	orig := strings.Split(dep, ".")
	cur := m
	var phys []string
	for idx, seg := range orig {
		for {
			if cur == nil {
				return nil, fmt.Errorf("%s.%s depends on %q: no model for %q", m.Name, fieldName, dep, seg)
			}
			sf := cur.Fields[seg]
			if sf == nil {
				return nil, fmt.Errorf("%s.%s depends on %q: no field %q on %s",
					m.Name, fieldName, dep, seg, cur.Name)
			}
			if sf.DelegatedFrom != "" {
				// The physical hop is cur -> delegate through its m2o.
				hop := sf.DelegatedField
				if hf := cur.Fields[hop]; hf == nil || hf.Type != "many2one" {
					return nil, fmt.Errorf("%s.%s depends on %q: missing delegate link %q on %s",
						m.Name, fieldName, dep, hop, cur.Name)
				}
				phys = append(phys, hop)
				cur = r.Models[sf.DelegatedFrom]
				continue
			}
			phys = append(phys, seg)
			if idx < len(orig)-1 {
				co, _ := sf.Attrs["comodel"].(string)
				next := r.Models[co]
				if next == nil {
					return nil, fmt.Errorf("%s.%s: %q has no comodel to traverse", m.Name, fieldName, seg)
				}
				cur = next
			}
			break
		}
	}
	return phys, nil
}

// fieldAccess is the concrete storage location of a field access after
// following delegation links.
type fieldAccess struct {
	Model string
	ID    int
	Field string
	Def   *Field
}

// resolveAccess follows delegated proxy fields to the record that actually
// stores the field. For a non-delegated field it returns the input location.
// ok is false when the model/field does not exist or a delegate link is
// nil/broken.
func (e *Env) resolveAccess(model string, id int, field string) (fieldAccess, bool) {
	for depth := 0; depth < 32; depth++ {
		m := e.Reg.Models[model]
		if m == nil {
			return fieldAccess{}, false
		}
		fd := m.Fields[field]
		if fd == nil {
			return fieldAccess{}, false
		}
		if fd.DelegatedFrom == "" {
			return fieldAccess{Model: model, ID: id, Field: field, Def: fd}, true
		}
		rec, ok := e.Store.Get(model, id)
		if !ok {
			return fieldAccess{}, false
		}
		did, ok := ToInt(rec[fd.DelegatedField])
		if !ok || did == 0 {
			return fieldAccess{}, false
		}
		model, id = fd.DelegatedFrom, did
	}
	return fieldAccess{}, false
}

// delegateGroup collects delegated values targeting one delegate link during
// Create/Write.
type delegateGroup struct {
	model string
	field string // host m2o field pointing at model
	vals  Attrs
	names []string
}

// splitDelegated separates own fields from delegated ones, grouped by
// delegate link in deterministic (model, field) order.
func splitDelegated(m *Model, vals Attrs) (Attrs, []*delegateGroup) {
	own := Attrs{}
	byKey := map[[2]string]*delegateGroup{}
	for field, v := range vals {
		fd := m.Fields[field]
		if fd != nil && fd.DelegatedFrom != "" {
			key := [2]string{fd.DelegatedFrom, fd.DelegatedField}
			g := byKey[key]
			if g == nil {
				g = &delegateGroup{model: fd.DelegatedFrom, field: fd.DelegatedField, vals: Attrs{}}
				byKey[key] = g
			}
			g.vals[field] = v
			g.names = append(g.names, field)
			continue
		}
		own[field] = v
	}
	keys := make([][2]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	groups := make([]*delegateGroup, 0, len(keys))
	for _, k := range keys {
		groups = append(groups, byKey[k])
	}
	return own, groups
}
