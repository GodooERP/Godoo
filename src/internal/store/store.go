// Package store mirrors Odoo's database initialization process
// (odoo/service/db.py): connect to the maintenance database, create the
// target database if it does not exist, then initialize it.
//
// Schema decision (Phase 4): generic JSONB storage, not per-model tables.
//
//	godoo_records(model, id, data jsonb)   -- every model instance
//	godoo_counters(model, next_id)         -- per-model id allocation
//	godoo_sequences(code, value)           -- business sequences
//	godoo_schema_version(version)          -- init marker
//
// Rationale: the registry is runtime metadata composed at boot from
// compiled-in modules; fields change by recompiling/rebooting. Per-model
// tables would need DDL churn for every field addition/removal and a
// migration story Odoo itself only loosely has. One generic schema
// initializes identically for any module set, keeps boot init trivial,
// and Phase 5's domain compiler can query jsonb (or fetch+filter in Go
// for the framework phase). Per-model tables remain possible later for
// specific hot models without changing the Env/Store API.
package store

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"godoo/internal/config"
	"godoo/internal/orm"
)

var validIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// SchemaVersion is recorded in godoo_schema_version at init.
const SchemaVersion = 1

func connURL(cfg *config.Config, database string) string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.DBUser, cfg.DBPassword),
		Host:   net.JoinHostPort(cfg.DBHost, fmt.Sprint(cfg.DBPort)),
		Path:   "/" + database,
	}
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}

// EnsureDatabase creates cfg.DBName (owned by cfg.DBUser) if it does not
// exist, mirroring Odoo's _create_empty_database: connect to 'postgres',
// CREATE DATABASE ... ENCODING 'UTF8' TEMPLATE <db_template> ('C' collate
// with template0). Existing databases are reused untouched.
func EnsureDatabase(ctx context.Context, cfg *config.Config) error {
	if !validIdent.MatchString(cfg.DBName) {
		return fmt.Errorf("invalid database name %q", cfg.DBName)
	}
	if !validIdent.MatchString(cfg.DBTemplate) {
		return fmt.Errorf("invalid db_template %q", cfg.DBTemplate)
	}
	conn, err := pgx.Connect(ctx, connURL(cfg, "postgres"))
	if err != nil {
		return fmt.Errorf("connect to maintenance database: %w", err)
	}
	defer conn.Close(ctx)

	var exists bool
	if err := conn.QueryRow(ctx,
		"SELECT true FROM pg_database WHERE datname = $1", cfg.DBName,
	).Scan(&exists); err != nil && err != pgx.ErrNoRows {
		return fmt.Errorf("check database exists: %w", err)
	}
	if exists {
		slog.Info("database already exists, reusing", "db", cfg.DBName)
		return nil
	}
	var stmt string
	if cfg.DBTemplate == "template0" {
		stmt = fmt.Sprintf(`CREATE DATABASE "%s" OWNER "%s" ENCODING 'UTF8' LC_COLLATE 'C' LC_CTYPE 'C' TEMPLATE template0`,
			cfg.DBName, cfg.DBUser)
	} else {
		stmt = fmt.Sprintf(`CREATE DATABASE "%s" OWNER "%s" ENCODING 'UTF8' TEMPLATE %s`,
			cfg.DBName, cfg.DBUser, cfg.DBTemplate)
	}
	if _, err := conn.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("create database %s: %w", cfg.DBName, err)
	}
	slog.Info("database created", "db", cfg.DBName, "owner", cfg.DBUser, "template", cfg.DBTemplate)
	return nil
}

// InitSchema initializes the target database (mirroring the post-create
// steps in Odoo's _create_empty_database: pg_trgm extension best-effort,
// then schema). Returns a pool against the target database.
func InitSchema(ctx context.Context, cfg *config.Config) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, connURL(cfg, cfg.DBName))
	if err != nil {
		return nil, fmt.Errorf("connect to database %s: %w", cfg.DBName, err)
	}
	init := func() error {
		if _, err := pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS pg_trgm"); err != nil {
			slog.Warn("could not create pg_trgm extension", "err", err)
		}
		for _, stmt := range []string{
			`CREATE TABLE IF NOT EXISTS godoo_schema_version (
				version integer PRIMARY KEY,
				initialized_at timestamptz NOT NULL DEFAULT now())`,
			`CREATE TABLE IF NOT EXISTS godoo_records (
				model text NOT NULL,
				id bigint NOT NULL,
				data jsonb NOT NULL DEFAULT '{}'::jsonb,
				PRIMARY KEY (model, id))`,
			`CREATE INDEX IF NOT EXISTS godoo_records_model_idx ON godoo_records(model)`,
			`CREATE TABLE IF NOT EXISTS godoo_counters (
				model text PRIMARY KEY,
				next_id bigint NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS godoo_sequences (
				code text PRIMARY KEY,
				value bigint NOT NULL)`,
		} {
			if _, err := pool.Exec(ctx, stmt); err != nil {
				return err
			}
		}
		_, err := pool.Exec(ctx,
			"INSERT INTO godoo_schema_version(version) VALUES($1) ON CONFLICT DO NOTHING",
			SchemaVersion)
		return err
	}
	if err := init(); err != nil {
		pool.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return pool, nil
}

// querier is satisfied by both *pgxpool.Pool and pgx.Tx.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PGStore is the PostgreSQL-backed orm.Store (generic JSONB rows).
type PGStore struct {
	pool *pgxpool.Pool // nil when tx-backed
	q    querier
}

// NewPGStore wraps a pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool, q: pool}
}

// BeginTx starts a transaction and returns a tx-backed store plus
// commit/rollback funcs. The Phase 5 request layer runs each call_kw in
// one transaction so failed operations roll back with no partial writes.
func (s *PGStore) BeginTx(ctx context.Context) (orm.Store, func() error, func() error, error) {
	if s.pool == nil {
		return nil, nil, nil, fmt.Errorf("BeginTx requires a pool-backed store")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	return &PGStore{q: tx},
		func() error { return tx.Commit(ctx) },
		func() error { return tx.Rollback(ctx) },
		nil
}

// decodeAttrs decodes a JSONB record. Numbers come back as float64
// (standard JSON semantics); callers convert with orm.ToFloat/ToInt.
func decodeAttrs(raw []byte) (orm.Attrs, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	out := make(orm.Attrs, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out, nil
}

func (s *PGStore) Get(model string, id int) (orm.Attrs, bool) {
	var raw []byte
	err := s.q.QueryRow(context.Background(),
		"SELECT data FROM godoo_records WHERE model=$1 AND id=$2", model, id,
	).Scan(&raw)
	if err != nil {
		return nil, false
	}
	attrs, err := decodeAttrs(raw)
	if err != nil {
		return nil, false
	}
	return attrs, true
}

func (s *PGStore) Put(model string, id int, vals orm.Attrs) error {
	raw, err := json.Marshal(vals)
	if err != nil {
		return err
	}
	_, err = s.q.Exec(context.Background(), `
		INSERT INTO godoo_records(model, id, data) VALUES($1,$2,$3::jsonb)
		ON CONFLICT(model,id) DO UPDATE SET data=EXCLUDED.data`,
		model, id, string(raw))
	return err
}

func (s *PGStore) Delete(model string, id int) error {
	_, err := s.q.Exec(context.Background(),
		"DELETE FROM godoo_records WHERE model=$1 AND id=$2", model, id)
	return err
}

var validField = regexp.MustCompile(`^[A-Za-z0-9_\.]+$`)

func (s *PGStore) Search(model, field string, val any) []int {
	if !validField.MatchString(field) {
		return nil
	}
	raw, err := json.Marshal(val)
	if err != nil {
		return nil
	}
	// Field names come from the registry (code-defined); validated above
	// and emitted as a JSON path literal. Values stay parameterized.
	query := fmt.Sprintf("SELECT id FROM godoo_records WHERE model=$1 AND data->'%s' = $2::jsonb ORDER BY id", field)
	rows, err := s.q.Query(context.Background(), query, model, string(raw))
	if err != nil {
		slog.Warn("store search failed", "model", model, "field", field, "err", err)
		return nil
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, int(id))
		}
	}
	return ids
}

func (s *PGStore) All(model string) map[int]orm.Attrs {
	out := map[int]orm.Attrs{}
	rows, err := s.q.Query(context.Background(),
		"SELECT id, data FROM godoo_records WHERE model=$1 ORDER BY id", model)
	if err != nil {
		slog.Warn("store all failed", "model", model, "err", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err == nil {
			if attrs, err := decodeAttrs(raw); err == nil {
				out[int(id)] = attrs
			}
		}
	}
	return out
}

func (s *PGStore) NextID(model string) (int, error) {
	var id int64
	err := s.q.QueryRow(context.Background(), `
		INSERT INTO godoo_counters(model, next_id) VALUES($1, 1001)
		ON CONFLICT(model) DO UPDATE SET next_id = godoo_counters.next_id + 1
		RETURNING next_id`, model).Scan(&id)
	return int(id), err
}

func (s *PGStore) NextSeq(code string) (int, error) {
	var v int64
	err := s.q.QueryRow(context.Background(), `
		INSERT INTO godoo_sequences(code, value) VALUES($1, 1)
		ON CONFLICT(code) DO UPDATE SET value = godoo_sequences.value + 1
		RETURNING value`, code).Scan(&v)
	return int(v), err
}
