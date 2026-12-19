package orm

// Engine features business modules need beyond computes:
//
//	defaults    Attrs{"default": "draft"} or a DefaultFn(env)
//	sequences   env.NextSeq("sale.order") (like ir.sequence)
//	constraints ModelDef.Constrains (@api.constrains), run at end of Flush

import (
	"log/slog"
	"sort"
)

type pendingCheck struct{ Model, Method string }

// NextSeq returns the next value of a named sequence (starts at 1),
// allocated by the store. On store failure it logs and returns 0 —
// sequence allocation failing means the store is down.
func (e *Env) NextSeq(code string) int {
	n, err := e.Store.NextSeq(code)
	if err != nil {
		slog.Error("sequence allocation failed", "code", code, "err", err)
		return 0
	}
	return n
}

func overlaps(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

func keysOf(rec Attrs) []string {
	out := make([]string, 0, len(rec))
	for k := range rec {
		out = append(out, k)
	}
	return out
}

// queueChecks schedules the constraints that watch any of the given fields.
func (e *Env) queueChecks(model string, fields []string, ids []int) {
	m := e.Reg.Models[model]
	if m == nil {
		return
	}
	for _, con := range m.constraints {
		if !overlaps(con.Fields, fields) {
			continue
		}
		k := pendingCheck{model, con.Method}
		if e.checks == nil {
			e.checks = map[pendingCheck]map[int]bool{}
		}
		if e.checks[k] == nil {
			e.checks[k] = map[int]bool{}
		}
		for _, id := range ids {
			e.checks[k][id] = true
		}
	}
}

// runChecks runs after all computes settled, so constraints on stored
// computed fields see final values. A failure discards the pending queue
// (a real implementation rolls the transaction back here).
func (e *Env) runChecks() error {
	for len(e.checks) > 0 {
		keys := make([]pendingCheck, 0, len(e.checks))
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
		if _, err := e.Call(k.Model, ids, k.Method); err != nil {
			e.checks = nil
			e.todo = map[fieldKey]map[int]bool{}
			return err
		}
	}
	return nil
}
