package orm

import "fmt"

// computeRanks assigns topological ranks to computed fields and rejects
// circular compute dependencies. Lower ranks execute first.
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
