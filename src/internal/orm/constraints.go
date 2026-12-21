package orm

import "sort"

// Constraint is an @api.constrains("fields"...) on method Method.
type Constraint struct {
	Fields []string
	Method string
}

type pendingConstraint struct{ Model, Method string }

// stringKeys returns the keys in values; callers sort when order matters.
func stringKeys(values Attrs) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

// containsAny reports whether the two string slices share an element.
func containsAny(a, b []string) bool {
	for _, left := range a {
		for _, right := range b {
			if left == right {
				return true
			}
		}
	}
	return false
}

// queueConstraints schedules the constraints that watch any of the given
// fields.
func (e *Env) queueConstraints(model string, fields []string, ids []int) {
	m := e.Reg.Models[model]
	if m == nil {
		return
	}
	for _, constraint := range m.constraints {
		if !containsAny(constraint.Fields, fields) {
			continue
		}
		key := pendingConstraint{model, constraint.Method}
		if e.checks == nil {
			e.checks = map[pendingConstraint]map[int]bool{}
		}
		if e.checks[key] == nil {
			e.checks[key] = map[int]bool{}
		}
		for _, id := range ids {
			e.checks[key][id] = true
		}
	}
}

// runConstraints runs after all computes settled, so constraints on stored
// computed fields see final values. A failure discards the pending queue
// (the request transaction rolls back here).
func (e *Env) runConstraints() error {
	for len(e.checks) > 0 {
		keys := make([]pendingConstraint, 0, len(e.checks))
		for k := range e.checks {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].Model != keys[j].Model {
				return keys[i].Model < keys[j].Model
			}
			return keys[i].Method < keys[j].Method
		})
		k := keys[0]
		set := e.checks[k]
		delete(e.checks, k)
		var ids []int
		for id := range set {
			if e.exists(k.Model, id) {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		sort.Ints(ids)
		if _, err := e.Invoke(k.Model, ids, k.Method); err != nil {
			e.checks = nil
			e.todo = map[fieldKey]map[int]bool{}
			return err
		}
	}
	return nil
}
