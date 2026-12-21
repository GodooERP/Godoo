package store_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"godoo/internal/config"
	"godoo/internal/orm"
	"godoo/internal/store"
)

const testDB = "godoo_test_backend"

// setupPG creates the scratch DB via the server's own EnsureDatabase,
// initializes schema, and registers cleanup (pool close, then drop).
// Skips when PostgreSQL is unavailable.
func setupPG(t *testing.T) (*config.Config, *pgxpool.Pool) {
	t.Helper()
	cfg, err := config.Load([]string{"-c", "../../console.conf", "-d", testDB})
	if err != nil {
		t.Skipf("load test config: %v", err)
	}
	ctx := context.Background()
	if err := store.EnsureDatabase(ctx, cfg); err != nil {
		t.Skipf("postgres unavailable, skipping: %v", err)
	}
	pool, err := store.InitSchema(ctx, cfg)
	if err != nil {
		t.Skipf("init schema: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		dsn := fmt.Sprintf("postgres://%s:%s@%s:%d/postgres?sslmode=disable",
			cfg.DBUser, cfg.DBPassword, cfg.DBHost, cfg.DBPort)
		conn, err := pgx.Connect(context.Background(), dsn)
		if err == nil {
			_, _ = conn.Exec(context.Background(),
				fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", testDB))
			_ = conn.Close(context.Background())
		}
	})
	return cfg, pool
}

func testModule() *orm.Module {
	return &orm.Module{Name: "pgtest", Models: []orm.ModelDef{
		{
			Name: "sale.order",
			Fields: []orm.FieldDef{
				{Name: "line_ids", Type: "one2many", Attrs: orm.Attrs{"comodel": "sale.order.line", "inverse": "order_id"}},
				{Name: "amount_total", Type: "float", Attrs: orm.Computed("_compute_total", "line_ids.subtotal")},
			},
			Methods: map[string]orm.Method{
				"_compute_total": func(c *orm.Call, _ ...any) (any, error) {
					out := map[int]any{}
					for _, id := range c.IDs {
						total := 0.0
						for _, lid := range c.Env.Search("sale.order.line", "order_id", id) {
							s := orm.ToFloat(c.Env.Read("sale.order.line", lid, "subtotal"))
							total += s
						}
						out[id] = total
					}
					return out, nil
				},
			},
		},
		{
			Name: "sale.order.line",
			Fields: []orm.FieldDef{
				{Name: "order_id", Type: "many2one", Attrs: orm.Attrs{"comodel": "sale.order"}},
				{Name: "qty", Type: "float"},
				{Name: "price", Type: "float"},
				{Name: "subtotal", Type: "float", Attrs: orm.Computed("_compute_subtotal", "qty", "price")},
			},
			Methods: map[string]orm.Method{
				"_compute_subtotal": func(c *orm.Call, _ ...any) (any, error) {
					out := map[int]any{}
					for _, id := range c.IDs {
						q := orm.ToFloat(c.Env.Read(c.Model.Name, id, "qty"))
						p := orm.ToFloat(c.Env.Read(c.Model.Name, id, "price"))
						out[id] = q * p
					}
					return out, nil
				},
			},
		},
	}}
}

func mustRegistry(t *testing.T) *orm.Registry {
	t.Helper()
	reg, err := orm.LoadRegistry(map[string]*orm.Module{"pgtest": testModule()}, []string{"pgtest"})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestPGCRUDComputeRoundTrip(t *testing.T) {
	_, pool := setupPG(t)
	reg := mustRegistry(t)
	env := orm.NewEnvironmentWithStore(reg, store.NewPGStore(pool))

	oid, err := env.Create("sale.order", orm.Attrs{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Create("sale.order.line", orm.Attrs{"order_id": oid, "qty": 2.0, "price": 10.0}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Create("sale.order.line", orm.Attrs{"order_id": oid, "qty": 1.0, "price": 5.0}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("sale.order", oid, "amount_total"); got != 25.0 {
		t.Fatalf("amount_total = %v, want 25", got)
	}

	// Reconnect with a fresh pool/env: data must persist, integer FKs must
	// survive JSON round-trip (affected() casts order_id to int).
	ctx := context.Background()
	pool2, err := store.InitSchema(ctx, mustCfg(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool2.Close()
	env2 := orm.NewEnvironmentWithStore(reg, store.NewPGStore(pool2))
	if got := env2.Read("sale.order", oid, "amount_total"); got != 25.0 {
		t.Fatalf("after reconnect amount_total = %v, want 25", got)
	}
	if lines := env2.Search("sale.order.line", "order_id", oid); len(lines) != 2 {
		t.Fatalf("search lines by order_id = %v, want 2 ids", lines)
	}
	// Write through the reopened env and flush: cascade over PG data.
	line := env2.Search("sale.order.line", "order_id", oid)[0]
	if err := env2.Write("sale.order.line", []int{line}, orm.Attrs{"qty": 3.0}); err != nil {
		t.Fatal(err)
	}
	if err := env2.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env2.Read("sale.order", oid, "amount_total"); got != 35.0 { // 3*10+5
		t.Fatalf("amount_total after PG write+flush = %v, want 35", got)
	}
	// Business sequences survive on PG too.
	if n, _ := env2.Store.NextSeq("pgtest"); n != 1 {
		t.Fatalf("pg sequence first = %d, want 1", n)
	}
	if n, _ := env2.Store.NextSeq("pgtest"); n != 2 {
		t.Fatalf("pg sequence second = %d, want 2", n)
	}
}

func mustCfg(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load([]string{"-c", "../../console.conf", "-d", testDB})
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestPGTransactionRollbackAndCommit(t *testing.T) {
	_, pool := setupPG(t)
	reg := mustRegistry(t)
	pg := store.NewPGStore(pool)
	ctx := context.Background()

	// Rolled-back create is invisible afterwards.
	txStore, _, rollback, err := pg.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	envTx := orm.NewEnvironmentWithStore(reg, txStore)
	ghost, err := envTx.Create("sale.order", orm.Attrs{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rollback(); err != nil {
		t.Fatal(err)
	}
	env := orm.NewEnvironmentWithStore(reg, pg)
	if _, ok := env.Store.Get("sale.order", ghost); ok {
		t.Fatal("rolled-back record must not be visible")
	}

	// Committed create persists.
	txStore2, commit, rollback2, err := pg.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	envTx2 := orm.NewEnvironmentWithStore(reg, txStore2)
	real, err := envTx2.Create("sale.order", orm.Attrs{})
	if err != nil {
		t.Fatal(err)
	}
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	_ = rollback2() // no-op after commit (pgx.ErrTxClosed), ignored
	if _, ok := env.Store.Get("sale.order", real); !ok {
		t.Fatal("committed record must be visible")
	}
}
