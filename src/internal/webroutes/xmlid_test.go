package webroutes

import (
	"regexp"
	"testing"

	"godoo/internal/orm"
)

func TestXMLIDSeedAndEnsure(t *testing.T) {
	_, newEnv := testServer(t) // runs SeedAdmin
	env := newEnv()

	// SeedAdmin registered the framework xmlids (Python base data names).
	model, id, ok := env.XMLIDLookup("base.user_admin")
	if !ok || model != "res.users" {
		t.Fatalf("base.user_admin lookup = %q,%d,%v", model, id, ok)
	}
	if got := env.Read("res.users", id, "login"); got != "admin" {
		t.Fatalf("base.user_admin login = %v", got)
	}
	cmodel, cid, ok := env.XMLIDLookup("base.main_company")
	if !ok || cmodel != "res.company" {
		t.Fatalf("base.main_company lookup = %q,%d,%v", cmodel, cid, ok)
	}

	// EnsureXMLID prefers the registered base.main_company.
	if xid, ok := env.EnsureXMLID("res.company", cid); !ok || xid != "base.main_company" {
		t.Fatalf("EnsureXMLID(company) = %q,%v, want base.main_company", xid, ok)
	}

	// A record without any xmlid gets a synthetic __export__ one,
	// persisted and stable across calls.
	uid, err := env.Create("res.users", orm.Attrs{"login": "bob", "name": "Bob"})
	if err != nil {
		t.Fatal(err)
	}
	xid, ok := env.EnsureXMLID("res.users", uid)
	if !ok || !regexp.MustCompile(`^__export__\.res_users_\d+_[0-9a-f]{8}$`).MatchString(xid) {
		t.Fatalf("EnsureXMLID(new user) = %q,%v", xid, ok)
	}
	xid2, _ := env.EnsureXMLID("res.users", uid)
	if xid2 != xid {
		t.Fatalf("EnsureXMLID not stable: %q vs %q", xid, xid2)
	}
	if m, rid, ok := env.XMLIDLookup(xid); !ok || m != "res.users" || rid != uid {
		t.Fatalf("lookup synthetic = %q,%d,%v", m, rid, ok)
	}
	// Exactly one synthetic row for the record.
	n := 0
	for _, xidRow := range env.Store.Search("ir.model.data", "model", "res.users") {
		rec, ok := env.Store.Get("ir.model.data", xidRow)
		if !ok {
			continue
		}
		if v, _ := orm.ToInt(rec["res_id"]); v == uid {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("synthetic xmlid rows for new user = %d, want 1", n)
	}

	// RegisterXMLID upserts by (module, name): re-registering reassigns.
	other, err := env.Create("res.users", orm.Attrs{"login": "carol", "name": "Carol"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.RegisterXMLID("demo", "someone", "res.users", uid); err != nil {
		t.Fatal(err)
	}
	if err := env.RegisterXMLID("demo", "someone", "res.users", other); err != nil {
		t.Fatal(err)
	}
	if _, rid, ok := env.XMLIDLookup("demo.someone"); !ok || rid != other {
		t.Fatalf("upsert lookup res_id = %d,%v, want %d", rid, ok, other)
	}
}
