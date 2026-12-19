package orm

import "sort"

// Store persists records for the engine. The in-memory implementation
// backs tests/dev; the PostgreSQL implementation lives in
// godoo/internal/store (generic JSONB rows, see its schema decision).
type Store interface {
	// Get returns a copy of the record's fields.
	Get(model string, id int) (Attrs, bool)
	// Put replaces the record's fields wholesale.
	Put(model string, id int, vals Attrs) error
	// Delete removes the record if present.
	Delete(model string, id int) error
	// Search returns ids (ascending) where field == val.
	Search(model, field string, val any) []int
	// All returns copies of every record of a model, keyed by id.
	All(model string) map[int]Attrs
	// NextID allocates the next record id for a model (starting at 1001).
	NextID(model string) (int, error)
	// NextSeq allocates the next value of a named business sequence.
	NextSeq(code string) (int, error)
}

// MemoryStore is the in-memory Store implementation.
type MemoryStore struct {
	Data     map[string]map[int]Attrs
	counters map[string]int
	seqs     map[string]int
}

// NewMemoryStore creates an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		Data:     map[string]map[int]Attrs{},
		counters: map[string]int{},
		seqs:     map[string]int{},
	}
}

func (s *MemoryStore) Get(model string, id int) (Attrs, bool) {
	rec, ok := s.Data[model][id]
	if !ok {
		return nil, false
	}
	out := make(Attrs, len(rec))
	for k, v := range rec {
		out[k] = v
	}
	return out, true
}

func (s *MemoryStore) Put(model string, id int, vals Attrs) error {
	if s.Data[model] == nil {
		s.Data[model] = map[int]Attrs{}
	}
	cp := make(Attrs, len(vals))
	for k, v := range vals {
		cp[k] = v
	}
	s.Data[model][id] = cp
	return nil
}

func (s *MemoryStore) Delete(model string, id int) error {
	delete(s.Data[model], id)
	return nil
}

func (s *MemoryStore) Search(model, field string, val any) []int {
	var ids []int
	for id, rec := range s.Data[model] {
		if rec[field] == val {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	return ids
}

func (s *MemoryStore) All(model string) map[int]Attrs {
	out := map[int]Attrs{}
	for id, rec := range s.Data[model] {
		cp := make(Attrs, len(rec))
		for k, v := range rec {
			cp[k] = v
		}
		out[id] = cp
	}
	return out
}

func (s *MemoryStore) NextID(model string) (int, error) {
	s.counters[model]++
	if s.counters[model] <= 1000 {
		s.counters[model] = 1001
		return 1001, nil
	}
	return s.counters[model], nil
}

func (s *MemoryStore) NextSeq(code string) (int, error) {
	s.seqs[code]++
	if s.seqs[code] == 0 {
		s.seqs[code] = 1
	}
	return s.seqs[code], nil
}
