// Package orm is Godoo's model registry, in the go_sale prototype style:
// modules are plain Go values declaring partial model definitions, and
// Load builds one immutable registry from the installed module set at boot
// (reboot to change modules; no dynamic loading at runtime).
package orm

import "fmt"

// Attrs holds field attributes (required, comodel, compute, depends, ...).
type Attrs map[string]any

// FieldDef is partial: only attributes the module sets are present.
type FieldDef struct {
	Name  string
	Type  string // empty on redefinition = keep existing type
	Attrs Attrs
}

// Method is one layer of a method chain. Call c.Super(...) to reach the
// layer defined by an earlier module.
type Method func(c *Call, args ...any) (any, error)

// Constraint is @api.constrains("fields"...) on method Method.
type Constraint struct {
	Fields []string
	Method string
}

// DefaultFn computes a default at record creation time (engine uses it).
type DefaultFn func(e *Env) any

// ModelDef is one module's declaration about a model.
type ModelDef struct {
	Name    string   // _name ("" = pure extension of Inherit[0])
	Inherit []string // _inherit
	Fields  []FieldDef
	Methods map[string]Method

	Constrains []Constraint // @api.constrains
}

// Module is an addon: a named bundle of model definitions with dependencies.
type Module struct {
	Name    string
	Depends []string
	Models  []ModelDef
}

// UserError is Odoo's UserError / ValidationError (shown to the user).
type UserError struct{ Msg string }

func (u *UserError) Error() string { return u.Msg }

// NewUserError builds a UserError.
func NewUserError(format string, a ...any) error {
	return &UserError{Msg: fmt.Sprintf(format, a...)}
}

// Field is a composed field in the built registry.
type Field struct {
	Name    string
	Type    string
	Attrs   Attrs
	Touched []string // modules that defined or modified this field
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
}

// FieldOrder returns field names in definition order.
func (m *Model) FieldOrder() []string { return append([]string(nil), m.order...) }

// MethodModules returns the module chain for a method, oldest first.
func (m *Model) MethodModules(method string) []string {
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

// Registry is the built, immutable-after-Load model registry for the
// single supported database.
type Registry struct {
	Models   map[string]*Model
	Loaded   []string
	triggers map[string][]Trigger // "model.field" -> computed fields to recompute
	deps     map[fieldKey][]fieldKey
	rank     map[fieldKey]int
}
