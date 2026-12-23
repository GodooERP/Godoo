package orm

import (
	"strings"
	"testing"
)

// delegationCatalog builds a mini Odoo-like schema:
//
//	res.partner (name/email/display_name + tags o2m)
//	res.users  _inherits res.partner via required partner_id, computes label
//	res.employee _inherits res.partner via auto-created partner_id
//	res.manager  _inherits res.employee (delegation chain)
//	sale extends res.partner with customer_rank (must reach res.users)
func delegationCatalog() map[string]*Module {
	base := &Module{Name: "base", Models: []ModelDef{
		{
			Name: "res.partner",
			Fields: []FieldDef{
				{Name: "name", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "email", Type: "char"},
				{Name: "is_company", Type: "boolean", Attrs: Attrs{"default": false}},
				{Name: "parent_id", Type: "many2one", Attrs: Attrs{"comodel": "res.partner"}},
				{Name: "child_ids", Type: "one2many",
					Attrs: Attrs{"comodel": "res.partner", "inverse": "parent_id"}},
				{Name: "tag_ids", Type: "one2many",
					Attrs: Attrs{"comodel": "res.partner.tag", "inverse": "partner_id"}},
				{Name: "display_name", Type: "char", Attrs: Attrs{
					"compute": "_compute_display_name", "store": true,
					"depends": []string{"name", "email"}}},
			},
			Methods: map[string]Method{"_compute_display_name": computePartnerDisplayName},
		},
		{
			Name: "res.partner.tag",
			Fields: []FieldDef{
				{Name: "name", Type: "char"},
				{Name: "partner_id", Type: "many2one", Attrs: Attrs{"comodel": "res.partner"}},
			},
		},
		{
			Name:      "res.users",
			Delegates: map[string]string{"res.partner": "partner_id"},
			Fields: []FieldDef{
				{Name: "partner_id", Type: "many2one", Attrs: Attrs{
					"comodel": "res.partner", "required": true, "ondelete": "cascade"}},
				{Name: "login", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "password", Type: "char"},
				{Name: "label", Type: "char", Attrs: Attrs{
					"compute": "_compute_label", "store": true,
					"depends": []string{"name", "login"}}},
			},
			Methods: map[string]Method{
				"_compute_label": func(c *Call, _ ...any) (any, error) {
					out := map[int]any{}
					for _, id := range c.IDs {
						r := Rec{Env: c.Env, Model: c.Model.Name, ID: id}
						out[id] = r.Str("name") + "/" + r.Str("login")
					}
					return out, nil
				},
				"_check_partner_name": func(c *Call, _ ...any) (any, error) {
					for _, id := range c.IDs {
						if c.Env.Read("res.users", id, "name") == "bad" {
							return nil, NewUserError("name may not be 'bad'")
						}
					}
					return nil, nil
				},
			},
			Constrains: []Constraint{{Fields: []string{"name"}, Method: "_check_partner_name"}},
		},
		{
			Name:      "res.employee",
			Delegates: map[string]string{"res.partner": "partner_id"},
			Fields: []FieldDef{
				{Name: "job", Type: "char"},
			},
		},
		{
			Name:      "res.manager",
			Delegates: map[string]string{"res.employee": "employee_id"},
			Fields: []FieldDef{
				{Name: "title", Type: "char"},
			},
		},
	}}
	sale := &Module{Name: "sale", Depends: []string{"base"}, Models: []ModelDef{{
		Inherit: []string{"res.partner"},
		Fields: []FieldDef{
			{Name: "customer_rank", Type: "integer", Attrs: Attrs{"default": 0}},
		},
	}}}
	return map[string]*Module{"base": base, "sale": sale}
}

func computePartnerDisplayName(c *Call, _ ...any) (any, error) {
	out := map[int]any{}
	for _, id := range c.IDs {
		r := Rec{Env: c.Env, Model: c.Model.Name, ID: id}
		if name := r.Str("name"); name != "" {
			out[id] = name
		} else {
			out[id] = r.Str("email")
		}
	}
	return out, nil
}

func mustDelegationEnv(t *testing.T, install ...string) *Env {
	t.Helper()
	reg, err := LoadRegistry(delegationCatalog(), install)
	if err != nil {
		t.Fatal(err)
	}
	return NewEnvironment(reg)
}

func TestDelegationRegistryComposition(t *testing.T) {
	reg, err := LoadRegistry(delegationCatalog(), []string{"base", "sale"})
	if err != nil {
		t.Fatal(err)
	}
	users := reg.Models["res.users"]
	if got := users.Delegations()["res.partner"]; got != "partner_id" {
		t.Fatalf("res.users delegation = %q, want partner_id", got)
	}
	// Delegated fields appear as proxies, with compute/default/depends cleared.
	for _, fn := range []string{"name", "email", "is_company", "display_name", "tag_ids", "parent_id"} {
		f := users.Fields[fn]
		if f == nil {
			t.Fatalf("res.users missing delegated field %q", fn)
		}
		if f.DelegatedFrom != "res.partner" || f.DelegatedField != "partner_id" {
			t.Fatalf("res.users.%s = proxy(%s,%s), want res.partner via partner_id",
				fn, f.DelegatedFrom, f.DelegatedField)
		}
	}
	if f := users.Fields["display_name"]; f.Attrs["compute"] != nil || f.Attrs["depends"] != nil {
		t.Fatalf("delegated proxy must not keep compute/depends: %v", f.Attrs)
	}
	if _, ok := users.Fields["name"]; !ok {
		t.Fatal("name must be proxied")
	}
	// Local declarations win and are not proxies.
	if f := users.Fields["login"]; f.DelegatedFrom != "" {
		t.Fatal("login must stay local")
	}
	// A module extending the delegate after the host was defined still
	// propagates the new field to the host.
	if f := users.Fields["customer_rank"]; f == nil || f.DelegatedFrom != "res.partner" {
		t.Fatalf("customer_rank not propagated to res.users: %+v", f)
	}
	// Missing delegate links are auto-created with required + cascade.
	emp := reg.Models["res.employee"]
	link := emp.Fields["partner_id"]
	if link == nil || link.Type != "many2one" || link.Attrs["comodel"] != "res.partner" ||
		link.Attrs["required"] != true || link.Attrs["ondelete"] != "cascade" {
		t.Fatalf("auto delegation link = %+v", link)
	}
	// Chained delegation: res.manager -> res.employee -> res.partner.
	mgr := reg.Models["res.manager"]
	if f := mgr.Fields["name"]; f == nil || f.DelegatedFrom != "res.employee" ||
		f.DelegatedField != "employee_id" {
		t.Fatalf("chained proxy = %+v", f)
	}
	if f := mgr.Fields["job"]; f == nil || f.DelegatedFrom != "res.employee" {
		t.Fatalf("employee's own field not proxied: %+v", f)
	}
}

func TestDelegationCreateReadWriteAndTriggers(t *testing.T) {
	env := mustDelegationEnv(t, "base", "sale")
	uid, err := env.Create("res.users", Attrs{
		"login": "alice", "name": "Alice", "email": "alice@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	urec, _ := env.Store.Get("res.users", uid)
	pid, ok := ToInt(urec["partner_id"])
	if !ok || pid == 0 {
		t.Fatalf("res.users.partner_id = %v", urec["partner_id"])
	}
	if _, storedLocally := urec["name"]; storedLocally {
		t.Fatal("delegated field must not be stored on the host record")
	}
	prec, ok := env.Store.Get("res.partner", pid)
	if !ok || prec["name"] != "Alice" || prec["email"] != "alice@example.com" {
		t.Fatalf("delegate record = %v", prec)
	}
	if prec["is_company"] != false {
		t.Fatalf("delegate default not applied: is_company = %v", prec["is_company"])
	}
	if got := env.Read("res.users", uid, "name"); got != "Alice" {
		t.Fatalf("proxy read name = %v", got)
	}
	if got := env.Read("res.users", uid, "label"); got != "Alice/alice" {
		t.Fatalf("host compute from delegated field = %v, want Alice/alice", got)
	}
	if got := env.Read("res.partner", pid, "display_name"); got != "Alice" {
		t.Fatalf("delegate compute = %v, want Alice", got)
	}
	if got := env.DisplayName("res.users", uid); got != "Alice" {
		t.Fatalf("DisplayName(users) = %q, want Alice", got)
	}

	// Write a delegated field through the host.
	if err := env.Write("res.users", []int{uid}, Attrs{"email": "a2@example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("res.partner", pid, "email"); got != "a2@example.com" {
		t.Fatalf("delegated write did not reach partner: %v", got)
	}
	if rec, _ := env.Store.Get("res.users", uid); rec["email"] != nil {
		t.Fatal("delegated write must not be stored on the host record")
	}

	// Write on the delegate directly still triggers the host compute via
	// the expanded depends path (partner_id.name).
	if err := env.Write("res.partner", []int{pid}, Attrs{"name": "Alice B"}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("res.users", uid, "label"); got != "Alice B/alice" {
		t.Fatalf("host compute after delegate write = %v", got)
	}
	if got := env.Read("res.partner", pid, "display_name"); got != "Alice B" {
		t.Fatalf("delegate compute after write = %v", got)
	}

	// Host-local write does not touch the delegate.
	if err := env.Write("res.users", []int{uid}, Attrs{"login": "alice2"}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("res.partner", pid, "name"); got != "Alice B" {
		t.Fatalf("local write changed delegate name: %v", got)
	}
	if got := env.Read("res.users", uid, "label"); got != "Alice B/alice2" {
		t.Fatalf("host compute after local write = %v", got)
	}
}

func TestDelegationSearchDomainRelational(t *testing.T) {
	env := mustDelegationEnv(t, "base")
	uid, err := env.Create("res.users", Attrs{"login": "bob", "name": "Bob", "email": "bob@x.io"})
	if err != nil {
		t.Fatal(err)
	}
	uid2, _ := env.Create("res.users", Attrs{"login": "carol", "name": "Carol", "email": "carol@x.io"})
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	pid, _ := ToInt(env.Read("res.users", uid, "partner_id"))

	// Store.Search via Env.Search resolves proxy fields.
	if got := env.Search("res.users", "name", "Bob"); len(got) != 1 || got[0] != uid {
		t.Fatalf("Search(users, name) = %v, want [%d]", got, uid)
	}
	// SearchDomain on a delegated field.
	ids, err := env.SearchDomain("res.users", []any{[]any{"email", "ilike", "%x.io"}})
	if err != nil || len(ids) != 2 {
		t.Fatalf("SearchDomain proxy = %v, %v", ids, err)
	}
	ids, err = env.SearchDomain("res.users", []any{"|", []any{"name", "=", "Bob"}, []any{"login", "=", "carol"}})
	if err != nil || len(ids) != 2 {
		t.Fatalf("SearchDomain mixed = %v, %v", ids, err)
	}
	// Ordering through a delegated field.
	ordered := append([]int(nil), ids...)
	env.OrderIDs("res.users", ordered, "name asc")
	if len(ordered) != 2 || ordered[0] != uid || ordered[1] != uid2 {
		t.Fatalf("OrderIDs by proxy = %v", ordered)
	}
	// FieldValue exposes delegated scalar, m2o and o2m fields.
	v, err := env.FieldValue("res.users", uid, "name")
	if err != nil || v != "Bob" {
		t.Fatalf("FieldValue name = %v, %v", v, err)
	}
	tagID, err := env.Create("res.partner.tag", Attrs{"name": "vip", "partner_id": pid})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	v, err = env.FieldValue("res.users", uid, "tag_ids")
	if err != nil {
		t.Fatalf("FieldValue tag_ids: %v", err)
	}
	if got, ok := v.([]int); !ok || len(got) != 1 || got[0] != tagID {
		t.Fatalf("FieldValue tag_ids = %#v", v)
	}
	rec := Rec{Env: env, Model: "res.users", ID: uid}
	if tags := rec.Rel("tag_ids"); len(tags) != 1 || tags[0].ID != tagID || tags[0].Model != "res.partner.tag" {
		t.Fatalf("Rec.Rel on proxy = %+v", tags)
	}
	// Delegated many2one proxy + Follow/domain dotted path.
	parentID, err := env.Create("res.partner", Attrs{"name": "Parent Co"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Write("res.partner", []int{pid}, Attrs{"parent_id": parentID}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("res.users", uid, "parent_id"); got != parentID {
		t.Fatalf("proxy many2one read = %v, want %d", got, parentID)
	}
	if p := rec.Follow("parent_id"); p.Model != "res.partner" || p.ID != parentID {
		t.Fatalf("Follow proxy m2o = %+v", p)
	}
	v, err = env.FieldValue("res.users", uid, "parent_id")
	if err != nil {
		t.Fatal(err)
	}
	if pair, ok := v.([]any); !ok || pair[0] != parentID || pair[1] != "Parent Co" {
		t.Fatalf("FieldValue proxy m2o = %#v", v)
	}
	ids, err = env.SearchDomain("res.users", []any{[]any{"parent_id.name", "=", "Parent Co"}})
	if err != nil || len(ids) != 1 || ids[0] != uid {
		t.Fatalf("dotted domain through proxy = %v, %v", ids, err)
	}
	// child_of through delegated parent_id.
	childP, _ := env.Create("res.partner", Attrs{"name": "Child Co", "parent_id": parentID})
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	childUser, _ := env.Create("res.users", Attrs{"login": "dave", "partner_id": childP})
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	ids, err = env.SearchDomain("res.users", []any{[]any{"parent_id", "child_of", parentID}})
	if err != nil {
		t.Fatal(err)
	}
	foundChild := false
	for _, id := range ids {
		if id == childUser {
			foundChild = true
		}
	}
	if !foundChild {
		t.Fatalf("child_of proxy domain = %v, want user %d", ids, childUser)
	}
}

func TestDelegationConstraints(t *testing.T) {
	env := mustDelegationEnv(t, "base")
	// Host constraint watching a delegated field.
	if _, err := env.Create("res.users", Attrs{"login": "bad1", "name": "bad"}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err == nil || !strings.Contains(err.Error(), "may not be 'bad'") {
		t.Fatalf("constraint on delegated field via Create = %v", err)
	}
	env = mustDelegationEnv(t, "base")
	uid, err := env.Create("res.users", Attrs{"login": "ok", "name": "Good"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	// Writing the delegated field through the host queues the host constraint.
	if err := env.Write("res.users", []int{uid}, Attrs{"name": "bad"}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err == nil || !strings.Contains(err.Error(), "may not be 'bad'") {
		t.Fatalf("constraint on delegated field via Write = %v", err)
	}
}

func TestDelegationSharedDelegateAndUnlink(t *testing.T) {
	env := mustDelegationEnv(t, "base")
	// Explicit delegate reuse, shared by two hosts.
	pid, err := env.Create("res.partner", Attrs{"name": "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	u1, err := env.Create("res.users", Attrs{"login": "u1", "partner_id": pid})
	if err != nil {
		t.Fatal(err)
	}
	u2, err := env.Create("res.users", Attrs{"login": "u2", "partner_id": pid})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("res.users", u1, "name"); got != "Shared" {
		t.Fatalf("shared delegate read = %v", got)
	}
	// Writing a delegated field through one host updates the shared partner.
	if err := env.Write("res.users", []int{u1}, Attrs{"email": "shared@x.io"}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("res.users", u2, "email"); got != "shared@x.io" {
		t.Fatalf("shared delegate not updated: %v", got)
	}
	if err := env.Unlink("res.users", []int{u1}); err != nil {
		t.Fatal(err)
	}
	if _, ok := env.Store.Get("res.partner", pid); !ok {
		t.Fatal("shared delegate must survive while another host references it")
	}
	if err := env.Unlink("res.users", []int{u2}); err != nil {
		t.Fatal(err)
	}
	if _, ok := env.Store.Get("res.partner", pid); ok {
		t.Fatal("last unlink must remove the unreferenced delegate")
	}

	// Auto-created delegate is removed with its single host.
	uid, err := env.Create("res.users", Attrs{"login": "solo", "name": "Solo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	dpid, _ := ToInt(env.Read("res.users", uid, "partner_id"))
	if err := env.Unlink("res.users", []int{uid}); err != nil {
		t.Fatal(err)
	}
	if _, ok := env.Store.Get("res.partner", dpid); ok {
		t.Fatal("owned delegate must be deleted with its host")
	}

	// Writing a delegated field on a host with a broken delegate link errors.
	env.SeedRecord("res.users", 9001, Attrs{"login": "broken"})
	if err := env.Write("res.users", []int{9001}, Attrs{"name": "X"}); err == nil {
		t.Fatal("write with missing delegate link must error")
	}
}

func TestDelegationChain(t *testing.T) {
	env := mustDelegationEnv(t, "base")
	mid, err := env.Create("res.manager", Attrs{
		"title": "Boss", "job": "Manager", "name": "Mgr", "email": "mgr@x.io",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("res.manager", mid, "name"); got != "Mgr" {
		t.Fatalf("chain read name = %v", got)
	}
	if got := env.Read("res.manager", mid, "job"); got != "Manager" {
		t.Fatalf("chain read job = %v", got)
	}
	if got := env.Read("res.manager", mid, "title"); got != "Boss" {
		t.Fatalf("own field = %v", got)
	}
	if err := env.Write("res.manager", []int{mid}, Attrs{"name": "Mgr2"}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("res.manager", mid, "name"); got != "Mgr2" {
		t.Fatalf("chain write name = %v", got)
	}
	// Unlink cascades through the chain: manager -> employee -> partner.
	empID, _ := ToInt(env.Read("res.manager", mid, "employee_id"))
	pid, _ := ToInt(env.Read("res.employee", empID, "partner_id"))
	if err := env.Unlink("res.manager", []int{mid}); err != nil {
		t.Fatal(err)
	}
	if _, ok := env.Store.Get("res.employee", empID); ok {
		t.Fatal("chained delegate employee must be removed")
	}
	if _, ok := env.Store.Get("res.partner", pid); ok {
		t.Fatal("chained delegate partner must be removed")
	}
}

func TestDelegationValidation(t *testing.T) {
	valid := func(fields []FieldDef, delegates map[string]string, extra ...*Module) map[string]*Module {
		cat := map[string]*Module{"base": {Name: "base", Models: []ModelDef{{
			Name:   "parent.model",
			Fields: []FieldDef{{Name: "name", Type: "char"}},
		}}}}
		ms := []ModelDef{{Name: "child.model", Delegates: delegates, Fields: fields}}
		for _, ex := range extra {
			ms = append(ms, ex.Models...)
		}
		cat["child"] = &Module{Name: "child", Depends: []string{"base"}, Models: ms}
		return cat
	}
	cases := []struct {
		name      string
		fields    []FieldDef
		delegates map[string]string
		extra     []*Module
		wantErr   string
	}{
		{
			name:      "unknown delegate model",
			delegates: map[string]string{"nope.model": "x_id"},
			wantErr:   "unknown model",
		},
		{
			name:      "wrong field type",
			fields:    []FieldDef{{Name: "p_id", Type: "char"}},
			delegates: map[string]string{"parent.model": "p_id"},
			wantErr:   "must be many2one",
		},
		{
			name: "wrong comodel",
			fields: []FieldDef{{Name: "p_id", Type: "many2one", Attrs: Attrs{
				"comodel": "other.model", "required": true, "ondelete": "cascade"}}},
			delegates: map[string]string{"parent.model": "p_id"},
			wantErr:   "must point at",
		},
		{
			name: "not required",
			fields: []FieldDef{{Name: "p_id", Type: "many2one", Attrs: Attrs{
				"comodel": "parent.model", "ondelete": "cascade"}}},
			delegates: map[string]string{"parent.model": "p_id"},
			wantErr:   "must be required",
		},
		{
			name: "bad ondelete",
			fields: []FieldDef{{Name: "p_id", Type: "many2one", Attrs: Attrs{
				"comodel": "parent.model", "required": true, "ondelete": "set null"}}},
			delegates: map[string]string{"parent.model": "p_id"},
			wantErr:   "ondelete cascade or restrict",
		},
		{
			name: "cycle through extension",
			extra: []*Module{{Name: "cycle", Depends: []string{"child"}, Models: []ModelDef{{
				Inherit:   []string{"parent.model"},
				Delegates: map[string]string{"child.model": "child_id"},
				Fields: []FieldDef{{Name: "child_id", Type: "many2one", Attrs: Attrs{
					"comodel": "child.model", "required": true, "ondelete": "restrict"}}},
			}}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cat := valid(tc.fields, tc.delegates, tc.extra...)
			if len(tc.extra) > 0 {
				cat["child2"] = tc.extra[0]
				cat["child2"].Name = "cycle"
				cat["child2"].Depends = []string{"child"}
				// Load the cycle module too (it has to be part of the install set).
				_, err := LoadRegistry(cat, []string{"cycle"})
				if err == nil {
					t.Fatal("expected delegation cycle error")
				}
				if !strings.Contains(err.Error(), "cycle") {
					t.Fatalf("error = %v", err)
				}
				return
			}
			_, err := LoadRegistry(cat, []string{"child"})
			if err == nil {
				t.Fatalf("expected error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

// TestDelegationBuilderDeclares verifies the ModelBuilder sugar.
func TestDelegationBuilderDeclares(t *testing.T) {
	mod := Addon("demo", []string{"base"},
		Define("base.parent").Fields(Str("name")),
		Define("demo.child").Delegates(map[string]string{"base.parent": "parent_id"}).Fields(Str("code")),
	)
	reg, err := LoadRegistry(map[string]*Module{
		"base": {Name: "base", Models: []ModelDef{Define("base.parent").Fields(Str("name")).def}},
		"demo": mod,
	}, []string{"demo"})
	if err != nil {
		t.Fatal(err)
	}
	child := reg.Models["demo.child"]
	if child.Delegations()["base.parent"] != "parent_id" {
		t.Fatalf("delegation = %v", child.Delegations())
	}
	if f := child.Fields["name"]; f == nil || f.DelegatedFrom != "base.parent" {
		t.Fatalf("proxy field = %+v", f)
	}
}
