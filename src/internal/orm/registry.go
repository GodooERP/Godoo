// Package orm is Godoo's model registry, in the orm-godoo prototype style:
// modules are plain Go values declaring partial model definitions, and
// LoadRegistry builds one immutable registry from the installed module set
// at boot (reboot to change modules; no dynamic loading at runtime).
//
// Approach: runtime metadata (not codegen). LoadRegistry toposorts the
// installed modules and applies each ModelDef in order, exactly like Odoo
// does with type() + MRO, except the "class" is a metadata struct and the
// MRO is an ordered chain of method layers.
package orm

import (
	"fmt"
	"sort"
	"strings"
)

// ---------------------------------------------------------------------
// Declarations: what module authors write
// ---------------------------------------------------------------------

// Attrs holds field attributes (required, comodel, compute, depends, ...).
type Attrs map[string]any

// FieldDef is partial: only attributes the module sets are present.
type FieldDef struct {
	Name  string
	Type  string // empty on redefinition = keep existing type
	Attrs Attrs
}

// Method is one layer of a method chain. Call c.InvokeSuper(...) to reach
// the layer defined by an earlier module.
type Method func(c *Call, args ...any) (any, error)

// ModelDef is one module's declaration about a model.
type ModelDef struct {
	Name    string   // _name ("" = pure extension of Inherit[0])
	Inherit []string // _inherit
	// Delegates is Odoo's _inherits: delegate model -> many2one field on
	// this model. Its fields become proxy fields on this model stored on
	// the delegate record (see delegation.go).
	Delegates map[string]string
	Fields    []FieldDef
	Methods   map[string]Method

	Constrains []Constraint // @api.constrains
}

// Module is an addon: a named bundle of model definitions with dependencies.
type Module struct {
	Name    string
	Depends []string
	Models  []ModelDef
	// AutoInstall enables the module by default on a fresh database (when no
	// persisted ir.module.module row exists yet), the Odoo auto_install
	// analogue. Once a row exists its state decides.
	AutoInstall bool
}

// ---------------------------------------------------------------------
// Built registry: per-database, immutable after LoadRegistry
// ---------------------------------------------------------------------

// Field is a composed field in the built registry.
type Field struct {
	Name    string
	Type    string
	Attrs   Attrs
	Touched []string // modules that defined or modified this field

	// DelegatedFrom/DelegatedField mark a proxy field inherited via
	// _inherits: the value lives on the delegate record reached through
	// DelegatedField (a many2one on this model) on model DelegatedFrom.
	DelegatedFrom  string
	DelegatedField string
}

type layer struct {
	module string
	fn     Method
}

// Model is a composed model: fields merged across modules, method chains
// ordered oldest module first (last element is the outermost layer).
type Model struct {
	Name    string
	Fields  map[string]*Field
	order   []string
	methods map[string][]layer
	Mods    []string

	constraints []Constraint
	delegates   []Delegation
}

// FieldOrder returns field names in definition order.
func (m *Model) FieldOrder() []string { return append([]string(nil), m.order...) }

// MethodChain returns the module chain for a method, oldest first.
func (m *Model) MethodChain(method string) []string {
	var out []string
	for _, l := range m.methods[method] {
		out = append(out, l.module)
	}
	return out
}

// Constraints returns the model's @api.constrains declarations.
func (m *Model) Constraints() []Constraint {
	return append([]Constraint(nil), m.constraints...)
}

type fieldKey struct{ Model, Field string }

// Trigger maps a written field to computed fields to recompute.
type Trigger struct {
	Model string   // model of the computed field
	Field string   // the computed field
	Path  []string // full depends path from Model
	Pos   int      // records written live at position Pos of the path
}

// RankEntry is one computed field's dependency rank (see ranking.go).
type RankEntry struct {
	Model string
	Field string
	Rank  int
}

// Registry is the built, immutable-after-LoadRegistry model registry for
// the single supported database.
type Registry struct {
	Models map[string]*Model
	Loaded []string
	// Available maps every discovered module (enabled or not) to its declared
	// direct dependencies, so the enablement RPCs can walk the full module
	// graph without the disabled modules being composed.
	Available map[string][]string
	triggers  map[string][]Trigger // "model.field" -> computed fields to recompute
	deps      map[fieldKey][]fieldKey
	rank      map[fieldKey]int
}

// LoadRegistry builds a registry from the installed modules and their
// dependencies.
func LoadRegistry(all map[string]*Module, install []string) (*Registry, error) {
	mods, err := sortModulesByDependencies(all, install)
	if err != nil {
		return nil, err
	}
	r := &Registry{Models: map[string]*Model{}}
	r.Available = make(map[string][]string, len(all))
	for name, mod := range all {
		r.Available[name] = append([]string(nil), mod.Depends...)
	}
	for _, mod := range mods {
		r.Loaded = append(r.Loaded, mod.Name)
		for _, d := range mod.Models {
			if err := r.applyModelDefinition(mod, d); err != nil {
				return nil, fmt.Errorf("module %s: %w", mod.Name, err)
			}
		}
	}
	r.expandAllDelegatedFields()
	if err := r.validateDelegationCycles(); err != nil {
		return nil, err
	}
	if err := r.buildDependencyTriggers(); err != nil {
		return nil, err
	}
	return r, nil
}

// sortModulesByDependencies returns installed modules in deterministic
// dependency order.
func sortModulesByDependencies(all map[string]*Module, install []string) ([]*Module, error) {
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

// applyModelDefinition resolves inheritance and adds one module's model layer.
func (r *Registry) applyModelDefinition(mod *Module, d ModelDef) error {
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
		target.inheritMixin(parent)
	}
	target.applyModelLayer(mod.Name, d)
	if len(d.Delegates) > 0 {
		if err := r.installDelegates(target, d.Delegates); err != nil {
			return err
		}
	}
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

// inheritMixin copies a parent's fields and method chains underneath the
// target's.
func (m *Model) inheritMixin(p *Model) {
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

// applyModelLayer appends a module's fields, methods, and constraints to a
// model.
func (m *Model) applyModelLayer(module string, d ModelDef) {
	for _, fd := range d.Fields {
		m.mergeFieldDefinition(module, fd)
	}
	for name, fn := range d.Methods {
		m.methods[name] = append(m.methods[name], layer{module, fn})
	}
	m.constraints = append(m.constraints, d.Constrains...)
	m.Mods = append(m.Mods, module)
}

// mergeFieldDefinition applies Odoo-style partial redefinition: later
// modules only override the attributes they set; selection_add appends.
func (m *Model) mergeFieldDefinition(module string, fd FieldDef) {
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

// buildDependencyTriggers is the @api.depends tree. Every dotted path is
// validated against the final composed models, so typos fail at load, not
// at runtime. Delegated proxy segments are expanded to their physical
// delegate path (see expandDependencyPath), so a computed field on a host
// model reacts to writes on the delegate record.
func (r *Registry) buildDependencyTriggers() error {
	r.triggers = map[string][]Trigger{}
	r.deps = map[fieldKey][]fieldKey{}
	for _, mn := range r.sortedModelNames() {
		m := r.Models[mn]
		for _, fn := range m.order {
			f := m.Fields[fn]
			if f.DelegatedFrom != "" {
				continue // proxy fields never compute on the host
			}
			deps, _ := f.Attrs["depends"].([]string)
			for _, path := range deps {
				segs, err := r.expandDependencyPath(m, fn, path)
				if err != nil {
					return err
				}
				cur := m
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

// sortedModelNames returns model names in stable alphabetical order.
func (r *Registry) sortedModelNames() []string {
	names := make([]string, 0, len(r.Models))
	for n := range r.Models {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// ---------------------------------------------------------------------
// Runtime: environment, method dispatch, InvokeSuper
// ---------------------------------------------------------------------

// Env is the runtime environment: registry, record store, current user,
// and the pending-work queues filled by Write/Create/Unlink and drained
// by Flush.
type Env struct {
	Reg   *Registry
	Store Store
	// UID is the current user for audit fields (0 = system/no user).
	UID int

	todo     map[fieldKey]map[int]bool // pending recomputes
	checks   map[pendingConstraint]map[int]bool
	Computes []string // log of compute batches (tests/diagnostics)
}

// NewEnvironment creates an Env backed by the in-memory store.
func NewEnvironment(r *Registry) *Env {
	return &Env{
		Reg:   r,
		Store: NewMemoryStore(),
		todo:  map[fieldKey]map[int]bool{},
	}
}

// NewEnvironmentWithStore creates an Env backed by the given store (e.g.
// PostgreSQL).
func NewEnvironmentWithStore(r *Registry, s Store) *Env {
	e := NewEnvironment(r)
	e.Store = s
	return e
}

// SeedRecord inserts a record directly into the store (tests/fixtures).
func (e *Env) SeedRecord(model string, id int, v Attrs) {
	_ = e.Store.Put(model, id, v)
}

// Read returns one field value of one record (nil when absent). Delegated
// proxy fields resolve through the delegate m2o link to the delegate record.
func (e *Env) Read(model string, id int, field string) any {
	m := e.Reg.Models[model]
	if m == nil {
		return nil
	}
	if fd := m.Fields[field]; fd != nil && fd.DelegatedFrom != "" {
		acc, ok := e.resolveAccess(model, id, field)
		if !ok {
			return nil
		}
		return e.Read(acc.Model, acc.ID, acc.Field)
	}
	rec, ok := e.Store.Get(model, id)
	if !ok {
		return nil
	}
	return rec[field]
}

// exists reports whether a record is present in the store.
func (e *Env) exists(model string, id int) bool {
	_, ok := e.Store.Get(model, id)
	return ok
}

// Invoke dispatches by model and method name, the call_kw equivalent.
func (e *Env) Invoke(model string, ids []int, method string, args ...any) (any, error) {
	m := e.Reg.Models[model]
	if m == nil {
		return nil, fmt.Errorf("unknown model %q", model)
	}
	chain := m.methods[method]
	if len(chain) == 0 {
		return nil, fmt.Errorf("%s has no method %q", model, method)
	}
	c := &Call{Env: e, Model: m, IDs: ids, method: method, depth: len(chain) - 1}
	return chain[c.depth].fn(c, args...)
}

// Call is the execution context of one method layer.
type Call struct {
	Env    *Env
	Model  *Model
	IDs    []int
	method string
	depth  int // index of the currently executing layer
}

// FieldValue returns a field of the first record in this call.
func (c *Call) FieldValue(field string) any {
	if c.Env == nil || len(c.IDs) == 0 {
		return nil
	}
	return c.Env.Read(c.Model.Name, c.IDs[0], field)
}

// Get is an alias for FieldValue (first record of the call).
func (c *Call) Get(field string) any { return c.FieldValue(field) }

// InvokeSuper invokes the next-older layer, like Python's super().
func (c *Call) InvokeSuper(args ...any) (any, error) {
	if c.depth == 0 {
		return nil, fmt.Errorf("%s.%s: no super implementation", c.Model.Name, c.method)
	}
	chain := c.Model.methods[c.method]
	if c.depth-1 >= len(chain) {
		return nil, fmt.Errorf("%s.%s: super layer out of range", c.Model.Name, c.method)
	}
	next := *c
	next.depth = c.depth - 1
	return chain[next.depth].fn(&next, args...)
}

// ---------------------------------------------------------------------
// Introspection output
// ---------------------------------------------------------------------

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
		fmt.Fprintf(&b, "  field  %-16s %-9s %v  touched by %v", f.Name, f.Type, f.Attrs, f.Touched)
		if f.DelegatedFrom != "" {
			fmt.Fprintf(&b, "  [delegate %s via %s]", f.DelegatedFrom, f.DelegatedField)
		}
		b.WriteString("\n")
	}
	names := make([]string, 0, len(m.methods))
	for n := range m.methods {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "  method %-16s chain: %s\n", n, strings.Join(m.MethodChain(n), " -> "))
	}
	return b.String()
}

// PrintModel displays a model's fields and the module layers for each
// method (the Dump rendering, printed).
func (r *Registry) PrintModel(model string) {
	fmt.Print(r.Dump(model))
}

// PrintTriggers lists field writes and the computed fields they invalidate.
func (r *Registry) PrintTriggers() {
	fmt.Println("triggers (write on LEFT => recompute RIGHT):")
	keys := make([]string, 0, len(r.triggers))
	for k := range r.triggers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, t := range r.triggers[k] {
			fmt.Printf("  %-26s => %s.%s  via %s\n", k, t.Model, t.Field, strings.Join(t.Path, "."))
		}
	}
}

// RankedFields returns computed fields matching prefix, ordered by rank
// and name.
func (r *Registry) RankedFields(prefix string) []RankEntry {
	var entries []RankEntry
	for k, rank := range r.rank {
		if prefix == "" || k.Model == prefix || strings.HasPrefix(k.Model, prefix) {
			entries = append(entries, RankEntry{Model: k.Model, Field: k.Field, Rank: rank})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Rank != entries[j].Rank {
			return entries[i].Rank < entries[j].Rank
		}
		if entries[i].Model != entries[j].Model {
			return entries[i].Model < entries[j].Model
		}
		return entries[i].Field < entries[j].Field
	})
	return entries
}
