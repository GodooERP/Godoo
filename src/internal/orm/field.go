package orm

// Field constructors, the equivalent of fields.Char(...), fields.Many2one(...)
// in Python. Business modules write these against the registry.

// With returns a copy of a merged with the given key/value pairs.
func With(a Attrs, kv ...any) Attrs {
	out := Attrs{}
	for k, v := range a {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

// Char is a string field.
func Char(name string, a Attrs) FieldDef { return FieldDef{Name: name, Type: "char", Attrs: a} }

// Float is a floating-point field.
func Float(name string, a Attrs) FieldDef { return FieldDef{Name: name, Type: "float", Attrs: a} }

// Integer is an integer field.
func Integer(name string, a Attrs) FieldDef {
	return FieldDef{Name: name, Type: "integer", Attrs: a}
}

// LongText is a long-text field. (The builder DSL in field_builder.go
// uses Text for char fields, following the orm-godoo prototype.)
func LongText(name string, a Attrs) FieldDef { return FieldDef{Name: name, Type: "text", Attrs: a} }

// Boolean is a boolean field.
func Boolean(name string, a Attrs) FieldDef {
	return FieldDef{Name: name, Type: "boolean", Attrs: a}
}

// Date is a date field.
func Date(name string, a Attrs) FieldDef { return FieldDef{Name: name, Type: "date", Attrs: a} }

// Datetime is a datetime field.
func Datetime(name string, a Attrs) FieldDef {
	return FieldDef{Name: name, Type: "datetime", Attrs: a}
}

// Selection is a selection field with the given options.
func Selection(name string, opts []string, a Attrs) FieldDef {
	return FieldDef{Name: name, Type: "selection", Attrs: With(a, "selection", opts)}
}

// Many2one is a many2one field to comodel.
func Many2one(name, comodel string, a Attrs) FieldDef {
	return FieldDef{Name: name, Type: "many2one", Attrs: With(a, "comodel", comodel)}
}

// One2many is a one2many field to comodel via inverse.
func One2many(name, comodel, inverse string, a Attrs) FieldDef {
	return FieldDef{Name: name, Type: "one2many", Attrs: With(a, "comodel", comodel, "inverse", inverse)}
}

// Computed returns the attrs for a stored computed field:
// @api.depends(...) + compute method name.
func Computed(method string, depends ...string) Attrs {
	return Attrs{"compute": method, "store": true, "depends": depends}
}
