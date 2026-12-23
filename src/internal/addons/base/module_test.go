package base

import (
	"strings"
	"testing"

	"godoo/internal/orm"
)

func moduleTestCatalog() (map[string]*orm.Module, *orm.Env) {
	all := map[string]*orm.Module{
		"base":       Module(),
		"blog":       {Name: "blog", Depends: []string{"base"}},
		"blog_extra": {Name: "blog_extra", Depends: []string{"blog"}},
	}
	reg, err := orm.LoadRegistry(all, []string{"base"})
	if err != nil {
		panic(err)
	}
	return all, orm.NewEnvironment(reg)
}

func moduleID(t *testing.T, env *orm.Env, name string) int {
	t.Helper()
	ids := env.Store.Search("ir.module.module", "name", name)
	if len(ids) == 0 {
		t.Fatalf("no ir.module.module row for %q", name)
	}
	return ids[0]
}

func moduleState(t *testing.T, env *orm.Env, name string) string {
	t.Helper()
	rec, ok := env.Store.Get("ir.module.module", moduleID(t, env, name))
	if !ok {
		t.Fatalf("module %q row missing", name)
	}
	st, _ := rec["state"].(string)
	return st
}

// TestModuleEnableDisableRoundTrip covers on-demand enablement through the
// RPC buttons: enabling flags a module and its dependencies "to install",
// the next boot composes them, and disabling flags dependents "to remove"
// or reverts a pending install.
func TestModuleEnableDisableRoundTrip(t *testing.T) {
	all, env := moduleTestCatalog()
	if _, err := orm.ResolveEnablement(env, all); err != nil {
		t.Fatal(err)
	}
	if got := moduleState(t, env, "blog_extra"); got != orm.ModuleUninstalled {
		t.Fatalf("fresh blog_extra state = %q, want uninstalled", got)
	}

	// Enabling blog_extra also flags its dependency blog.
	res, err := env.Invoke("ir.module.module", []int{moduleID(t, env, "blog_extra")}, "button_install")
	if err != nil {
		t.Fatal(err)
	}
	if action, _ := res.(map[string]any); action["type"] != "ir.actions.client" || action["tag"] != "reload" {
		t.Fatalf("button_install returned %v, want reload client action", res)
	}
	if got := moduleState(t, env, "blog"); got != orm.ModuleToInstall {
		t.Fatalf("blog state = %q, want to install", got)
	}
	if got := moduleState(t, env, "blog_extra"); got != orm.ModuleToInstall {
		t.Fatalf("blog_extra state = %q, want to install", got)
	}

	// Next boot applies the pending installs.
	en, err := orm.ResolveEnablement(env, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(en.Active) != 3 { // base, blog, blog_extra
		t.Fatalf("Active = %v, want base+blog+blog_extra", en.Active)
	}
	if got := moduleState(t, env, "blog_extra"); got != orm.ModuleInstalled {
		t.Fatalf("applied blog_extra state = %q, want installed", got)
	}

	// base cannot be disabled.
	if _, err := env.Invoke("ir.module.module", []int{moduleID(t, env, "base")}, "button_uninstall"); err == nil ||
		!strings.Contains(err.Error(), "base") {
		t.Fatalf("uninstall base err = %v, want refusal", err)
	}
	// blog is required by enabled blog_extra.
	if _, err := env.Invoke("ir.module.module", []int{moduleID(t, env, "blog")}, "button_uninstall"); err == nil ||
		!strings.Contains(err.Error(), "blog_extra") {
		t.Fatalf("uninstall required module err = %v, want dependent refusal", err)
	}

	// Disable blog_extra, apply at boot, then disable blog.
	if _, err := env.Invoke("ir.module.module", []int{moduleID(t, env, "blog_extra")}, "button_uninstall"); err != nil {
		t.Fatal(err)
	}
	if got := moduleState(t, env, "blog_extra"); got != orm.ModuleToRemove {
		t.Fatalf("blog_extra state = %q, want to remove", got)
	}
	en, err = orm.ResolveEnablement(env, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"base", "blog"}; strings.Join(en.Active, ",") != strings.Join(want, ",") {
		t.Fatalf("Active = %v, want %v", en.Active, want)
	}
	if got := moduleState(t, env, "blog_extra"); got != orm.ModuleUninstalled {
		t.Fatalf("blog_extra state = %q, want uninstalled after removal", got)
	}

	if _, err := env.Invoke("ir.module.module", []int{moduleID(t, env, "blog")}, "button_uninstall"); err != nil {
		t.Fatal(err)
	}
	en, err = orm.ResolveEnablement(env, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"base"}; strings.Join(en.Active, ",") != strings.Join(want, ",") {
		t.Fatalf("Active = %v, want %v", en.Active, want)
	}
}

func TestModuleUninstallRevertsPendingInstall(t *testing.T) {
	all, env := moduleTestCatalog()
	if _, err := orm.ResolveEnablement(env, all); err != nil {
		t.Fatal(err)
	}
	id := moduleID(t, env, "blog")
	if _, err := env.Invoke("ir.module.module", []int{id}, "button_install"); err != nil {
		t.Fatal(err)
	}
	if got := moduleState(t, env, "blog"); got != orm.ModuleToInstall {
		t.Fatalf("blog state = %q, want to install", got)
	}
	if _, err := env.Invoke("ir.module.module", []int{id}, "button_uninstall"); err != nil {
		t.Fatal(err)
	}
	if got := moduleState(t, env, "blog"); got != orm.ModuleUninstalled {
		t.Fatalf("blog state = %q, want uninstalled (not to remove)", got)
	}
}

func TestModuleButtonsRejectUnknownModule(t *testing.T) {
	all, env := moduleTestCatalog()
	if _, err := orm.ResolveEnablement(env, all); err != nil {
		t.Fatal(err)
	}
	ghost, err := env.Create("ir.module.module", orm.Attrs{
		"name": "ghost", "state": orm.ModuleUninstalled,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Invoke("ir.module.module", []int{ghost}, "button_install"); err == nil ||
		!strings.Contains(err.Error(), "not available") {
		t.Fatalf("install unknown module err = %v, want not available", err)
	}
	if _, err := env.Invoke("ir.module.module", []int{ghost}, "button_uninstall"); err == nil ||
		!strings.Contains(err.Error(), "not available") {
		t.Fatalf("uninstall unknown module err = %v, want not available", err)
	}
}
