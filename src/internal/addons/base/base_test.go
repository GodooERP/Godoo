package base

import (
	"testing"

	"godoo/internal/auth"
	"godoo/internal/orm"
)

func testRegistry(t *testing.T) *orm.Registry {
	t.Helper()
	reg, err := orm.LoadRegistry(map[string]*orm.Module{"base": Module()}, []string{"base"})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// TestActionGet mirrors the web client's My Preferences flow: the
// res.users.action_get RPC must return the preferences act_window bound
// to the seeded preferences view when present.
func TestActionGet(t *testing.T) {
	env := orm.NewEnvironment(testRegistry(t))
	env.SeedRecord("ir.ui.view", 42, orm.Attrs{
		"name": "res.users.preferences.form", "model": "res.users",
	})

	res, err := env.Invoke("res.users", []int{7}, "action_get")
	if err != nil {
		t.Fatal(err)
	}
	action, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("action_get returned %T, want map[string]any", res)
	}
	if action["type"] != "ir.actions.act_window" || action["res_model"] != "res.users" ||
		action["view_mode"] != "form" || action["target"] != "new" {
		t.Fatalf("unexpected action: %v", action)
	}
	views, ok := action["views"].([]any)
	if !ok || len(views) != 1 {
		t.Fatalf("views = %v, want one [id form] entry", action["views"])
	}
	pair, ok := views[0].([]any)
	if !ok || len(pair) != 2 || pair[0] != 42 || pair[1] != "form" {
		t.Fatalf("views[0] = %v, want [42 form]", views[0])
	}

	// Without a seeded preferences view it still returns a usable action
	// (the client falls back to the default form view for the model).
	env2 := orm.NewEnvironment(testRegistry(t))
	res, err = env2.Invoke("res.users", []int{7}, "action_get")
	if err != nil {
		t.Fatal(err)
	}
	if _, has := res.(map[string]any)["views"]; has {
		t.Fatalf("unseeded action_get carried views: %v", res)
	}
}

// TestPreferencesWizard covers the pieces behind My Preferences' Python
// wizard shape: tz_offset compute, preference_save's reload_context
// action, and the change.password.own wizard end to end.
func TestPreferencesWizard(t *testing.T) {
	env := orm.NewEnvironment(testRegistry(t))
	uid, err := env.Create("res.users", orm.Attrs{
		"login": "greta", "name": "Greta", "tz": "Europe/Budapest",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	// December in Budapest is CET (+0100); assert the %z-ish shape.
	switch got := env.Read("res.users", uid, "tz_offset"); got {
	case "+0100", "+0200":
	default:
		t.Fatalf("tz_offset = %v, want +0100/+0200", got)
	}

	res, err := env.Invoke("res.users", []int{uid}, "preference_save")
	if err != nil {
		t.Fatal(err)
	}
	if res.(map[string]any)["tag"] != "reload_context" {
		t.Fatalf("preference_save = %v, want reload_context", res)
	}
	res, err = env.Invoke("res.users", []int{uid}, "preference_change_password")
	if err != nil {
		t.Fatal(err)
	}
	if res.(map[string]any)["res_model"] != "change.password.own" {
		t.Fatalf("preference_change_password = %v", res)
	}

	// Mismatched confirmation is rejected at Flush.
	if _, err := env.Create("change.password.own", orm.Attrs{
		"new_password": "abc12345", "confirm_password": "abc12346",
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err == nil {
		t.Fatal("mismatched passwords passed Flush, want constraint error")
	}

	// Matching confirmation changes the current user's password.
	env.UID = uid
	wiz, err := env.Create("change.password.own", orm.Attrs{
		"new_password": "s3cret-new", "confirm_password": "s3cret-new",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	res, err = env.Invoke("change.password.own", []int{wiz}, "change_password")
	if err != nil {
		t.Fatal(err)
	}
	if res.(map[string]any)["tag"] != "reload" {
		t.Fatalf("change_password = %v, want reload", res)
	}
	stored, _ := env.Read("res.users", uid, "password").(string)
	if !auth.VerifyPassword("s3cret-new", stored) {
		t.Fatal("password was not updated to the new password")
	}
	if _, ok := env.Store.Get("change.password.own", wiz); ok {
		t.Fatal("wizard record must be unlinked after change_password")
	}
}
