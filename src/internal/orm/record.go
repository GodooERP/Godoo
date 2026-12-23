package orm

// Rec is a single-record view over an Env: the per-record programming
// model the builder DSL (model_builder.go) is written against. Values
// are read through ToFloat/ToInt because stores may round-trip numbers
// (e.g. JSONB decodes every number as float64).

import "fmt"

type Rec struct {
	Env   *Env
	Model string
	ID    int
}

// Get returns the stored value of this record's field.
func (r Rec) Get(field string) any {
	return r.Env.Read(r.Model, r.ID, field)
}

// Str reads a field as a string, returning the zero value for other types.
func (r Rec) Str(field string) string {
	value, _ := r.Get(field).(string)
	return value
}

// Num reads a field as a float64 (0 when non-numeric).
func (r Rec) Num(field string) float64 {
	return ToFloat(r.Get(field))
}

// Int reads a field as an int (0 when non-numeric).
func (r Rec) Int(field string) int {
	n, _ := ToInt(r.Get(field))
	return n
}

// Bool reads a field as a boolean (numeric non-zero counts as true).
func (r Rec) Bool(field string) bool {
	if b, ok := r.Get(field).(bool); ok {
		return b
	}
	return ToFloat(r.Get(field)) != 0
}

// Set writes values to this record and queues dependent work for a later
// flush.
func (r Rec) Set(values Attrs) error {
	return r.Env.Write(r.Model, []int{r.ID}, values)
}

// Label returns the record's name, or a model-and-id fallback when
// unnamed.
func (r Rec) Label() string {
	if name := r.Str("name"); name != "" {
		return name
	}
	return fmt.Sprintf("%s#%d", r.Model, r.ID)
}

// Rel returns records connected through this one-to-many field. Delegated
// proxy o2m fields resolve against the delegate record.
func (r Rec) Rel(field string) []Rec {
	acc, ok := r.Env.resolveAccess(r.Model, r.ID, field)
	if !ok || acc.Def == nil || acc.Def.Type != "one2many" {
		return nil
	}
	comodel, _ := acc.Def.Attrs["comodel"].(string)
	inverse, _ := acc.Def.Attrs["inverse"].(string)

	var records []Rec
	for _, id := range r.Env.Search(comodel, inverse, acc.ID) {
		records = append(records, Rec{Env: r.Env, Model: comodel, ID: id})
	}
	return records
}

// Follow returns the record referenced by this many-to-one field. Works for
// own and delegated proxy m2o fields alike (r.Get resolves delegation).
func (r Rec) Follow(field string) Rec {
	m := r.Env.Reg.Models[r.Model]
	if m == nil {
		return Rec{Env: r.Env}
	}
	fieldDef := m.Fields[field]
	if fieldDef == nil {
		return Rec{Env: r.Env, Model: "", ID: 0}
	}
	comodel, _ := fieldDef.Attrs["comodel"].(string)
	id, _ := ToInt(r.Get(field))
	return Rec{Env: r.Env, Model: comodel, ID: id}
}

// Sum adds the numeric value of field across all supplied records.
func Sum(records []Rec, field string) float64 {
	total := 0.0
	for _, record := range records {
		total += record.Num(field)
	}
	return total
}

// CountIf returns how many records satisfy keep.
func CountIf(records []Rec, keep func(Rec) bool) int {
	count := 0
	for _, record := range records {
		if keep(record) {
			count++
		}
	}
	return count
}
