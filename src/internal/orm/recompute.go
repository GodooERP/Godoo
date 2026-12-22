package orm

// Trigger execution: turns "field X changed on these records" into
// "recompute field Y on exactly these other records", batched,
// deduplicated and in dependency order.
//
//	Write/Create/Unlink -> mark(): queue affected computed fields
//	Flush               -> lowest rank first, one call per batch,
//	                       cascade mark() when a value really changed
//
// Rank = 1 + max rank of computed fields it depends on; cycles are
// rejected at registry load time.

import (
	"fmt"
	"sort"
)

// Search returns ids of model where field == val (used to follow one2many).
// Searching a delegated proxy field searches the delegate model and maps
// matching delegate ids back to host records through the delegate link.
func (e *Env) Search(model, field string, val any) []int {
	m := e.Reg.Models[model]
	if m == nil {
		return nil
	}
	if fd := m.Fields[field]; fd != nil && fd.DelegatedFrom != "" {
		delegateIDs := e.Search(fd.DelegatedFrom, field, val)
		var out []int
		for _, did := range delegateIDs {
			out = append(out, e.Store.Search(model, fd.DelegatedField, did)...)
		}
		out = dedupe(out)
		sort.Ints(out)
		return out
	}
	return e.Store.Search(model, field, val)
}

func dedupe(ids []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// pathModels returns the model at each position of a hop path:
// [root, model after hop 0, model after hop 1, ...].
func (r *Registry) pathModels(root string, hops []string) []*Model {
	out := []*Model{r.Models[root]}
	for _, seg := range hops {
		cur := out[len(out)-1]
		if cur == nil {
			return out
		}
		f := cur.Fields[seg]
		if f == nil {
			return out
		}
		co, _ := f.Attrs["comodel"].(string)
		out = append(out, r.Models[co])
	}
	return out
}

// affected maps records that were written (living at position t.Pos of the
// path) back to the records of the computed field's own model.
func (e *Env) affected(t Trigger, written []int) []int {
	hops := t.Path[:t.Pos]
	models := e.Reg.pathModels(t.Model, hops)
	if len(models) != len(hops)+1 {
		return nil
	}
	ids := written
	for j := len(hops) - 1; j >= 0; j-- {
		f := models[j].Fields[hops[j]]
		if f == nil {
			return nil
		}
		var next []int
		switch f.Type {
		case "one2many":
			inv, _ := f.Attrs["inverse"].(string)
			for _, id := range ids {
				if p, ok := ToInt(e.Read(models[j+1].Name, id, inv)); ok {
					next = append(next, p)
				}
			}
		case "many2one":
			for _, id := range ids {
				next = append(next, e.Search(models[j].Name, hops[j], id)...)
			}
		}
		ids = dedupe(next)
		if len(ids) == 0 {
			return nil
		}
	}
	return ids
}

func (e *Env) enqueue(k fieldKey, ids []int) {
	if e.todo == nil {
		e.todo = map[fieldKey]map[int]bool{}
	}
	if e.todo[k] == nil {
		e.todo[k] = map[int]bool{}
	}
	for _, id := range ids {
		e.todo[k][id] = true
	}
}

// mark queues every computed field that depends on model.field for ids.
func (e *Env) mark(model, field string, ids []int) {
	for _, t := range e.Reg.triggers[model+"."+field] {
		if aff := e.affected(t, ids); len(aff) > 0 {
			e.enqueue(fieldKey{t.Model, t.Field}, aff)
		}
	}
}

// Write updates fields on records and queues dependent recomputes and
// constraints. Nothing is recomputed until Flush. Delegated proxy fields are
// routed to the delegate record through its m2o link.
func (e *Env) Write(model string, ids []int, vals Attrs) error {
	m := e.Reg.Models[model]
	if m == nil {
		return fmt.Errorf("unknown model %q", model)
	}
	for _, id := range ids {
		if !e.exists(model, id) {
			return fmt.Errorf("%s#%d does not exist", model, id)
		}
	}
	for field := range vals {
		if _, ok := m.Fields[field]; !ok {
			return fmt.Errorf("%s has no field %q", model, field)
		}
	}
	own, groups := splitDelegated(m, vals)
	for field, v := range own {
		// Mark before AND after: moving a line from order A to order B must
		// recompute both A (old value) and B (new value).
		e.mark(model, field, ids)
		for _, id := range ids {
			rec, _ := e.Store.Get(model, id)
			rec[field] = v
			if err := e.Store.Put(model, id, rec); err != nil {
				return err
			}
		}
		e.mark(model, field, ids)
	}
	// Audit stamp.
	if _, hasWriteDate := m.Fields["write_date"]; hasWriteDate {
		for _, id := range ids {
			rec, _ := e.Store.Get(model, id)
			rec["write_date"] = nowUTC()
			if e.UID != 0 {
				rec["write_uid"] = e.UID
			}
			if err := e.Store.Put(model, id, rec); err != nil {
				return err
			}
		}
	}
	// Route delegated fields to each host record's delegate.
	for _, g := range groups {
		for _, id := range ids {
			rec, ok := e.Store.Get(model, id)
			if !ok {
				continue
			}
			did, ok := ToInt(rec[g.field])
			if !ok || did == 0 {
				return fmt.Errorf("%s#%d has no %s record for delegated fields", model, id, g.field)
			}
			if err := e.Write(g.model, []int{did}, g.vals); err != nil {
				return err
			}
		}
	}
	e.queueConstraints(model, stringKeys(vals), ids)
	return nil
}

// Create inserts a record, applying field defaults (including DefaultFn)
// for fields the caller did not supply, and queues recomputes/constraints.
// Delegated fields are written to (and, when no delegate link id is given,
// create) the delegate record through the `_inherits` m2o link.
func (e *Env) Create(model string, vals Attrs) (int, error) {
	m := e.Reg.Models[model]
	if m == nil {
		return 0, fmt.Errorf("unknown model %q", model)
	}
	for field := range vals {
		if _, ok := m.Fields[field]; !ok {
			return 0, fmt.Errorf("%s has no field %q", model, field)
		}
	}
	own, groups := splitDelegated(m, vals)
	for _, g := range groups {
		if existing, ok := ToInt(own[g.field]); ok && existing != 0 {
			// Caller supplied an existing delegate record id: reuse it.
			if len(g.vals) > 0 {
				if err := e.Write(g.model, []int{existing}, g.vals); err != nil {
					return 0, err
				}
			}
			continue
		}
		did, err := e.Create(g.model, g.vals)
		if err != nil {
			return 0, err
		}
		own[g.field] = did
	}
	rec := Attrs{}
	for field, v := range own {
		rec[field] = v
	}
	for _, fn := range m.order {
		fd := m.Fields[fn]
		if fd.DelegatedFrom != "" {
			continue // defaults live on the delegate record
		}
		if _, given := rec[fn]; given {
			continue
		}
		if d, ok := fd.Attrs["default"]; ok {
			if f, isFn := d.(DefaultFn); isFn {
				d = f(e)
			}
			rec[fn] = d
		}
	}
	if _, ok := m.Fields["create_date"]; ok {
		if _, given := rec["create_date"]; !given {
			rec["create_date"] = nowUTC()
		}
	}
	if _, ok := m.Fields["write_date"]; ok {
		if _, given := rec["write_date"]; !given {
			rec["write_date"] = nowUTC()
		}
	}
	if e.UID != 0 {
		if _, ok := m.Fields["create_uid"]; ok {
			if _, given := rec["create_uid"]; !given {
				rec["create_uid"] = e.UID
			}
		}
		if _, ok := m.Fields["write_uid"]; ok {
			if _, given := rec["write_uid"]; !given {
				rec["write_uid"] = e.UID
			}
		}
	}
	id, err := e.Store.NextID(model)
	if err != nil {
		return 0, err
	}
	if err := e.Store.Put(model, id, rec); err != nil {
		return 0, err
	}
	for field := range own {
		e.mark(model, field, []int{id})
	}
	for _, fn := range m.order { // stored computed fields start dirty
		fd := m.Fields[fn]
		if fd.DelegatedFrom != "" {
			continue
		}
		if _, ok := fd.Attrs["compute"]; ok {
			e.enqueue(fieldKey{model, fn}, []int{id})
		}
	}
	constrFields := stringKeys(rec)
	if len(vals) > 0 {
		for _, fn := range stringKeys(vals) {
			constrFields = append(constrFields, fn)
		}
	}
	e.queueConstraints(model, constrFields, []int{id})
	return id, nil
}

// Unlink deletes records after resolving dependents (inverse values are
// still needed to queue recomputes on the parent side). Delegate records
// created through `_inherits` are removed when no remaining host record
// references them.
func (e *Env) Unlink(model string, ids []int) error {
	m := e.Reg.Models[model]
	if m == nil {
		return fmt.Errorf("unknown model %q", model)
	}
	type delegateRef struct {
		model string
		field string
		id    int
	}
	var refs []delegateRef
	if len(m.delegates) > 0 {
		seen := map[delegateRef]bool{}
		for _, d := range m.delegates {
			for _, id := range ids {
				rec, ok := e.Store.Get(model, id)
				if !ok {
					continue
				}
				if did, ok := ToInt(rec[d.Field]); ok && did != 0 {
					r := delegateRef{d.Model, d.Field, did}
					if !seen[r] {
						seen[r] = true
						refs = append(refs, r)
					}
				}
			}
		}
	}
	for _, fn := range m.order {
		fd := m.Fields[fn]
		if fd.DelegatedFrom != "" {
			continue
		}
		e.mark(model, fn, ids)
	}
	for _, id := range ids {
		if err := e.Store.Delete(model, id); err != nil {
			return err
		}
	}
	for k := range e.todo { // deleted records never get recomputed
		if k.Model == model {
			for _, id := range ids {
				delete(e.todo[k], id)
			}
		}
	}
	// Remove now-unreferenced delegate records (recursively for chains).
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].model != refs[j].model {
			return refs[i].model < refs[j].model
		}
		return refs[i].id < refs[j].id
	})
	for _, r := range refs {
		if len(e.Store.Search(model, r.field, r.id)) > 0 {
			continue
		}
		if err := e.Unlink(r.model, []int{r.id}); err != nil {
			return err
		}
	}
	return nil
}

// Flush drains pending recomputes in rank order (one batched call per
// field), cascading on real changes, then runs queued constraints.
func (e *Env) Flush() error {
	for rounds := 0; len(e.todo) > 0; rounds++ {
		if rounds > 10000 {
			return fmt.Errorf("recompute did not converge")
		}
		keys := make([]fieldKey, 0, len(e.todo))
		for k := range e.todo {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			ri, rj := e.Reg.rank[keys[i]], e.Reg.rank[keys[j]]
			if ri != rj {
				return ri < rj
			}
			if keys[i].Model != keys[j].Model {
				return keys[i].Model < keys[j].Model
			}
			return keys[i].Field < keys[j].Field
		})
		k := keys[0]
		set := e.todo[k]
		delete(e.todo, k)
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
		if err := e.recompute(k, ids); err != nil {
			return err
		}
	}
	return e.runConstraints()
}

// recompute runs the compute method once for the whole batch. By convention
// it returns map[int]any (record id -> new value).
func (e *Env) recompute(k fieldKey, ids []int) error {
	m := e.Reg.Models[k.Model]
	if m == nil {
		return fmt.Errorf("unknown model %q", k.Model)
	}
	f := m.Fields[k.Field]
	if f == nil {
		return fmt.Errorf("%s has no field %q", k.Model, k.Field)
	}
	method, _ := f.Attrs["compute"].(string)
	if method == "" {
		return fmt.Errorf("%s.%s has no compute method", k.Model, k.Field)
	}
	e.Computes = append(e.Computes, fmt.Sprintf("%s.%s%v", k.Model, k.Field, ids))
	res, err := e.Invoke(k.Model, ids, method)
	if err != nil {
		return err
	}
	vals, ok := res.(map[int]any)
	if !ok {
		return fmt.Errorf("%s must return map[int]any", method)
	}
	var changed []int
	for _, id := range ids {
		rec, exists := e.Store.Get(k.Model, id)
		if !exists {
			continue
		}
		if rec[k.Field] != vals[id] {
			rec[k.Field] = vals[id]
			if err := e.Store.Put(k.Model, id, rec); err != nil {
				return err
			}
			changed = append(changed, id)
		}
	}
	if len(changed) > 0 { // cascade only when the value really changed
		e.mark(k.Model, k.Field, changed)
		e.queueConstraints(k.Model, []string{k.Field}, changed)
	}
	return nil
}
