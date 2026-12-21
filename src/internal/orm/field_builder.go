package orm

// Field builders: the fluent DSL form of field declaration, following the
// orm-godoo prototype. Names follow the prototype where they don't collide
// with the verbose constructors in field.go: Str is the char builder
// (prototype Text) because orm.Text/LongText naming is taken by the
// verbose long-text constructor; LongText is the DSL long-text builder.

type FieldBuilder struct {
	def     FieldDef
	compute Method
}

// newField initializes a field builder with its name, type, and attributes.
func newField(name, typ string, pairs ...any) FieldBuilder {
	return FieldBuilder{def: FieldDef{Name: name, Type: typ, Attrs: With(nil, pairs...)}}
}

// Str creates a character field builder.
func Str(name string) FieldBuilder { return newField(name, "char") }

// LongTextBuilder creates a long-text field builder. (Named distinctly
// from the verbose LongText constructor in field.go.)
func LongTextBuilder(name string) FieldBuilder { return newField(name, "text") }

// Number creates a floating-point field builder.
func Number(name string) FieldBuilder { return newField(name, "float") }

// Whole creates an integer field builder.
func Whole(name string) FieldBuilder { return newField(name, "integer") }

// Bool creates a boolean field builder.
func Bool(name string) FieldBuilder { return newField(name, "boolean") }

// Day creates a date field builder.
func Day(name string) FieldBuilder { return newField(name, "date") }

// Time creates a datetime field builder.
func Time(name string) FieldBuilder { return newField(name, "datetime") }

// Pick creates a selection field builder with the provided allowed options.
func Pick(name string, options ...string) FieldBuilder {
	return newField(name, "selection", "selection", options)
}

// Ref creates a many-to-one field builder pointing to comodel.
func Ref(name, comodel string) FieldBuilder {
	return newField(name, "many2one", "comodel", comodel)
}

// Many creates a one-to-many field builder linked through the inverse field.
func Many(name, comodel, inverse string) FieldBuilder {
	return newField(name, "one2many", "comodel", comodel, "inverse", inverse)
}

// Many2Many creates a many-to-many field builder pointing to comodel.
func Many2Many(name, comodel string) FieldBuilder {
	return newField(name, "many2many", "comodel", comodel)
}

// Binary creates a binary field builder.
func Binary(name string) FieldBuilder { return newField(name, "binary") }

// Image creates an image field builder.
func Image(name string) FieldBuilder { return newField(name, "image") }

// Monetary creates a monetary field builder.
func Monetary(name string) FieldBuilder { return newField(name, "monetary") }

// Required marks the field as required in its metadata.
func (b FieldBuilder) Required() FieldBuilder {
	b.def.Attrs = With(b.def.Attrs, "required", true)
	return b
}

// Tracked marks changes to the field as tracked in its metadata.
func (b FieldBuilder) Tracked() FieldBuilder {
	b.def.Attrs = With(b.def.Attrs, "tracking", true)
	return b
}

// Default sets the value or generator used when a record omits this field.
func (b FieldBuilder) Default(value any) FieldBuilder {
	b.def.Attrs = With(b.def.Attrs, "default", value)
	return b
}

// Attrs merges extra key/value attributes into the field definition
// (e.g. "currency_field" on a monetary computed field).
func (b FieldBuilder) Attrs(pairs ...any) FieldBuilder {
	b.def.Attrs = With(b.def.Attrs, pairs...)
	return b
}

// Computed configures a stored field and wraps its per-record function in
// a batch compute method named _compute_<field>.
func (b FieldBuilder) Computed(fn func(Rec) any, depends ...string) FieldBuilder {
	b.def.Attrs = With(b.def.Attrs,
		"compute", "_compute_"+b.def.Name, "store", true, "depends", depends)
	b.compute = func(c *Call, _ ...any) (any, error) {
		result := make(map[int]any, len(c.IDs))
		for _, id := range c.IDs {
			result[id] = fn(Rec{Env: c.Env, Model: c.Model.Name, ID: id})
		}
		return result, nil
	}
	return b
}
