package orm

import "fmt"

// Env is the runtime environment: registry, record store, and the
// pending-work queues filled by Write/Create/Unlink and drained by Flush.
type Env struct {
	Reg   *Registry
	Store Store
	// UID is the current user for audit fields (0 = system/no user).
	UID int

	todo     map[fieldKey]map[int]bool // pending recomputes
	checks   map[pendingCheck]map[int]bool
	Computes []string // log of compute batches (tests/diagnostics)
}

// NewEnv creates an Env backed by the in-memory store.
func NewEnv(r *Registry) *Env {
	return &Env{
		Reg:   r,
		Store: NewMemoryStore(),
		todo:  map[fieldKey]map[int]bool{},
	}
}

// NewEnvWithStore creates an Env backed by the given store (e.g. PostgreSQL).
func NewEnvWithStore(r *Registry, s Store) *Env {
	e := NewEnv(r)
	e.Store = s
	return e
}

// Seed inserts a record directly into the store (tests/fixtures).
func (e *Env) Seed(model string, id int, v Attrs) {
	_ = e.Store.Put(model, id, v)
}

// Read returns one field value of one record (nil when absent).
func (e *Env) Read(model string, id int, field string) any {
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

// Call dispatches by model and method name, the call_kw equivalent.
func (e *Env) Call(model string, ids []int, method string, args ...any) (any, error) {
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

// Get returns a field of the first record in this call.
func (c *Call) Get(field string) any {
	if c.Env == nil || len(c.IDs) == 0 {
		return nil
	}
	return c.Env.Read(c.Model.Name, c.IDs[0], field)
}

// Super invokes the next-older layer, like Python's super().
func (c *Call) Super(args ...any) (any, error) {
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
