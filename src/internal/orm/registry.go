package orm

import (
	"fmt"
	"sort"
	"strings"
)

// Load builds a registry from the installed modules and their dependencies.
func Load(all map[string]*Module, install []string) (*Registry, error) {
	mods, err := sortModules(all, install)
	if err != nil {
		return nil, err
	}
	r := &Registry{Models: map[string]*Model{}}
	for _, mod := range mods {
		r.Loaded = append(r.Loaded, mod.Name)
		for _, d := range mod.Models {
			if err := r.apply(mod, d); err != nil {
				return nil, fmt.Errorf("module %s: %w", mod.Name, err)
			}
		}
	}
	if err := r.buildTriggers(); err != nil {
		return nil, err
	}
	return r, nil
}

func sortModules(all map[string]*Module, install []string) ([]*Module, error) {
	var out []*Module
	state := map[string]int{} // 1 = visiting, 2 = done
	var visit func(n string) error
	visit = func(n string) error {
		m, ok := all[n]
		if !ok {
			return fmt.Errorf("unknown module %q", n)
		}
		switch state[n] {
		case 2:
			return nil
		case 1:
			return fmt.Errorf("dependency cycle at %q", n)
		}
		state[n] = 1
		deps := append([]string(nil), m.Depends...)
		sort.Strings(deps)
		for _, d := range deps {
			if err := visit(d); err != nil {
				return err
			}
		}
		state[n] = 2
		out = append(out, m)
		return nil
	}
	names := append([]string(nil), install...)
	sort.Strings(names)
	for _, n := range names {
		if err := visit(n); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *Registry) apply(mod *Module, d ModelDef) error {
	name := d.Name
	if name == "" {
		if len(d.Inherit) == 0 {
			return fmt.Errorf("model definition has neither _name nor _inherit")
		}
		name = d.Inherit[0]
	}
	target, exists := r.Models[name]
	if !exists {
		target = &Model{
			Name:    name,
			Fields:  map[string]*Field{},
			methods: map[string][]layer{},
		}
		target.addAuditFields()
		r.Models[name] = target
	}
	for _, p := range d.Inherit {
		if p == name { // plain extension of an existing model
			if !exists {
				return fmt.Errorf("extends unknown model %q", name)
			}
			continue
		}
		parent, ok := r.Models[p]
		if !ok {
			return fmt.Errorf("model %q inherits unknown model %q", name, p)
		}
		target.mixin(parent) // prototype inheritance / mixin
	}
	target.layerOn(mod.Name, d)
	return nil
}

// addAuditFields installs Odoo BaseModel's implicit audit fields on every
// newly created model (create_uid/write_uid/create_date/write_date).
func (m *Model) addAuditFields() {
	for _, fd := range []FieldDef{
		{Name: "create_uid", Type: "many2one", Attrs: Attrs{"comodel": "res.users"}},
		{Name: "write_uid", Type: "many2one", Attrs: Attrs{"comodel": "res.users"}},
		{Name: "create_date", Type: "datetime"},
		{Name: "write_date", Type: "datetime"},
	} {
		if _, ok := m.Fields[fd.Name]; !ok {
			attrs := fd.Attrs
			if attrs == nil {
				attrs = Attrs{}
			}
			m.Fields[fd.Name] = &Field{Name: fd.Name, Type: fd.Type, Attrs: attrs}
			m.order = append(m.order, fd.Name)
		}
	}
}

// mixin copies parent's fields and method chains underneath the target's.
func (m *Model) mixin(p *Model) {
	for _, fn := range p.order {
		if _, ok := m.Fields[fn]; ok {
			continue
		}
		pf := p.Fields[fn]
		cp := &Field{
			Name:    pf.Name,
			Type:    pf.Type,
			Attrs:   Attrs{},
			Touched: append([]string(nil), pf.Touched...),
		}
		for k, v := range pf.Attrs {
			cp.Attrs[k] = v
		}
		m.Fields[fn] = cp
		m.order = append(m.order, fn)
	}
	for name, layers := range p.methods {
		m.methods[name] = append(append([]layer(nil), layers...), m.methods[name]...)
	}
}

func (m *Model) layerOn(module string, d ModelDef) {
	for _, fd := range d.Fields {
		m.mergeField(module, fd)
	}
	for name, fn := range d.Methods {
		m.methods[name] = append(m.methods[name], layer{module, fn})
	}
	m.constraints = append(m.constraints, d.Constrains...)
	m.Mods = append(m.Mods, module)
}

// mergeField implements Odoo's partial redefinition: later modules only
// override the attributes they set; selection_add appends.
func (m *Model) mergeField(module string, fd FieldDef) {
	f, ok := m.Fields[fd.Name]
	if !ok {
		f = &Field{Name: fd.Name, Type: fd.Type, Attrs: Attrs{}}
		m.Fields[fd.Name] = f
		m.order = append(m.order, fd.Name)
	}
	if fd.Type != "" {
		f.Type = fd.Type
	}
	for k, v := range fd.Attrs {
		if k == "selection_add" {
			cur, _ := f.Attrs["selection"].([]string)
			add, _ := v.([]string)
			f.Attrs["selection"] = append(append([]string(nil), cur...), add...)
			continue
		}
		f.Attrs[k] = v
	}
	f.Touched = append(f.Touched, module)
}

// buildTriggers is the @api.depends tree. Every dotted path is validated
// against the final composed models, so typos fail at load, not at runtime.
func (r *Registry) buildTriggers() error {
	r.triggers = map[string][]Trigger{}
	r.deps = map[fieldKey][]fieldKey{}
	for _, mn := range r.modelNames() {
		m := r.Models[mn]
		for _, fn := range m.order {
			deps, _ := m.Fields[fn].Attrs["depends"].([]string)
			for _, path := range deps {
				cur := m
				segs := strings.Split(path, ".")
				for i, seg := range segs {
					sf, ok := cur.Fields[seg]
					if !ok {
						return fmt.Errorf("%s.%s depends on %q: no field %q on %s",
							m.Name, fn, path, seg, cur.Name)
					}
					key := cur.Name + "." + seg
					r.triggers[key] = append(r.triggers[key],
						Trigger{Model: m.Name, Field: fn, Path: segs[:i+1], Pos: i})
					self := fieldKey{m.Name, fn}
					r.deps[self] = append(r.deps[self], fieldKey{cur.Name, seg})
					// A one2many hop also changes when a child's inverse
					// many2one is written, created or deleted.
					if inv, _ := sf.Attrs["inverse"].(string); sf.Type == "one2many" && inv != "" {
						co, _ := sf.Attrs["comodel"].(string)
						ik := co + "." + inv
						r.triggers[ik] = append(r.triggers[ik],
							Trigger{Model: m.Name, Field: fn, Path: segs[:i+1], Pos: i + 1})
					}
					if i < len(segs)-1 {
						co, _ := sf.Attrs["comodel"].(string)
						next := r.Models[co]
						if next == nil {
							return fmt.Errorf("%s.%s: %q has no comodel to traverse",
								m.Name, fn, seg)
						}
						cur = next
					}
				}
			}
		}
	}
	return r.computeRanks()
}

func (r *Registry) modelNames() []string {
	names := make([]string, 0, len(r.Models))
	for n := range r.Models {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// computeRanks assigns topological ranks to computed fields and rejects
// circular compute dependencies.
func (r *Registry) computeRanks() error {
	r.rank = map[fieldKey]int{}
	state := map[fieldKey]int{} // 1 = visiting, 2 = done
	var visit func(k fieldKey) (int, error)
	visit = func(k fieldKey) (int, error) {
		switch state[k] {
		case 2:
			return r.rank[k], nil
		case 1:
			return 0, fmt.Errorf("circular compute dependency at %s.%s", k.Model, k.Field)
		}
		state[k] = 1
		rank := 0
		for _, d := range r.deps[k] {
			if d == k {
				// Self-dependency (e.g. hierarchy complete_name via
				// parent_id.complete_name): record-level acyclic by
				// construction; not a field-level cycle.
				continue
			}
			if _, computed := r.Models[d.Model].Fields[d.Field].Attrs["compute"]; !computed {
				continue
			}
			dr, err := visit(d)
			if err != nil {
				return 0, err
			}
			if dr+1 > rank {
				rank = dr + 1
			}
		}
		state[k] = 2
		r.rank[k] = rank
		return rank, nil
	}
	for k := range r.deps {
		if _, err := visit(k); err != nil {
			return err
		}
	}
	return nil
}

// Dump renders a model (layers, fields, method chains) for introspection.
func (r *Registry) Dump(model string) string {
	m := r.Models[model]
	if m == nil {
		return fmt.Sprintf("unknown model %q\n", model)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "model %s  (layers: %s)\n", m.Name, strings.Join(m.Mods, " -> "))
	for _, fn := range m.order {
		f := m.Fields[fn]
		fmt.Fprintf(&b, "  field  %-16s %-9s %v  touched by %v\n", f.Name, f.Type, f.Attrs, f.Touched)
	}
	names := make([]string, 0, len(m.methods))
	for n := range m.methods {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "  method %-16s chain: %s\n", n, strings.Join(m.MethodModules(n), " -> "))
	}
	return b.String()
}
