package orm

import (
	"reflect"
	"strings"
	"testing"
)

// enablementBase is a minimal stub of the base module: just the
// ir.module.module model ResolveEnablement reconciles.
func enablementBase() *Module {
	return &Module{Name: "base", Models: []ModelDef{
		{
			Name: "ir.module.module",
			Fields: []FieldDef{
				{Name: "name", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "state", Type: "char", Attrs: Attrs{"default": "uninstalled"}},
			},
		},
		{
			Name: "ir.model.data",
			Fields: []FieldDef{
				{Name: "module", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "name", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "model", Type: "char", Attrs: Attrs{"required": true}},
				{Name: "res_id", Type: "integer"},
				{Name: "complete_name", Type: "char"},
				{Name: "noupdate", Type: "boolean", Attrs: Attrs{"default": false}},
			},
		},
	}}
}

func bootstrapEnv(t *testing.T, all map[string]*Module) *Env {
	t.Helper()
	reg, err := LoadRegistry(all, []string{"base"})
	if err != nil {
		t.Fatal(err)
	}
	return NewEnvironment(reg)
}

func moduleStates(env *Env) map[string]string {
	out := map[string]string{}
	for _, rec := range env.Store.All("ir.module.module") {
		name, _ := rec["name"].(string)
		state, _ := rec["state"].(string)
		out[name] = state
	}
	return out
}

func setModuleState(t *testing.T, env *Env, name, state string) {
	t.Helper()
	ids := env.Store.Search("ir.module.module", "name", name)
	if len(ids) == 0 {
		t.Fatalf("no ir.module.module row for %s", name)
	}
	if err := env.Write("ir.module.module", []int{ids[0]}, Attrs{"state": state}); err != nil {
		t.Fatal(err)
	}
}

func TestResolveEnablementFreshDatabase(t *testing.T) {
	all := map[string]*Module{
		"base":  enablementBase(),
		"demo":  {Name: "demo", Depends: []string{"base"}, AutoInstall: true},
		"extra": {Name: "extra", Depends: []string{"base"}},
	}
	env := bootstrapEnv(t, all)
	en, err := ResolveEnablement(env, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"base", "demo"}; !reflect.DeepEqual(en.Active, want) {
		t.Fatalf("Active = %v, want %v", en.Active, want)
	}
	if want := []string{"base", "demo"}; !reflect.DeepEqual(en.Applied, want) {
		t.Fatalf("Applied = %v, want %v", en.Applied, want)
	}
	if len(en.Removed) != 0 || len(en.Unknown) != 0 {
		t.Fatalf("Removed=%v Unknown=%v, want empty", en.Removed, en.Unknown)
	}
	states := moduleStates(env)
	want := map[string]string{
		"base": ModuleInstalled, "demo": ModuleInstalled, "extra": ModuleUninstalled,
	}
	if !reflect.DeepEqual(states, want) {
		t.Fatalf("states = %v, want %v", states, want)
	}
}

func TestResolveEnablementEnableAndDisableAcrossBoots(t *testing.T) {
	all := map[string]*Module{
		"base": enablementBase(),
		"blog": {Name: "blog", Depends: []string{"base"}},
	}
	env := bootstrapEnv(t, all)
	if _, err := ResolveEnablement(env, all); err != nil {
		t.Fatal(err)
	}
	setModuleState(t, env, "blog", ModuleToInstall)

	// Next boot: "to install" becomes active and installed.
	boot2 := NewEnvironmentWithStore(env.Reg, env.Store)
	en, err := ResolveEnablement(boot2, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"base", "blog"}; !reflect.DeepEqual(en.Active, want) {
		t.Fatalf("Active after enable = %v, want %v", en.Active, want)
	}
	if want := []string{"blog"}; !reflect.DeepEqual(en.Applied, want) {
		t.Fatalf("Applied = %v, want %v", en.Applied, want)
	}
	if got := moduleStates(boot2)["blog"]; got != ModuleInstalled {
		t.Fatalf("blog state = %q, want installed", got)
	}

	// Disable request, then next boot drops the module.
	setModuleState(t, boot2, "blog", ModuleToRemove)
	boot3 := NewEnvironmentWithStore(env.Reg, env.Store)
	en, err = ResolveEnablement(boot3, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"base"}; !reflect.DeepEqual(en.Active, want) {
		t.Fatalf("Active after disable = %v, want %v", en.Active, want)
	}
	if want := []string{"blog"}; !reflect.DeepEqual(en.Removed, want) {
		t.Fatalf("Removed = %v, want %v", en.Removed, want)
	}
	if got := moduleStates(boot3)["blog"]; got != ModuleUninstalled {
		t.Fatalf("blog state = %q, want uninstalled", got)
	}
}

func TestResolveEnablementDependencyClosure(t *testing.T) {
	all := map[string]*Module{
		"base": enablementBase(),
		"mid":  {Name: "mid", Depends: []string{"base"}},
		"top":  {Name: "top", Depends: []string{"mid"}},
	}
	env := bootstrapEnv(t, all)
	if _, err := ResolveEnablement(env, all); err != nil {
		t.Fatal(err)
	}
	setModuleState(t, env, "top", ModuleToInstall)

	boot2 := NewEnvironmentWithStore(env.Reg, env.Store)
	en, err := ResolveEnablement(boot2, all)
	if err != nil {
		t.Fatal(err)
	}
	// Dependencies come first and are enabled implicitly.
	if want := []string{"base", "mid", "top"}; !reflect.DeepEqual(en.Active, want) {
		t.Fatalf("Active = %v, want %v", en.Active, want)
	}
	states := moduleStates(boot2)
	if states["mid"] != ModuleInstalled || states["top"] != ModuleInstalled {
		t.Fatalf("states = %v, want mid/top installed", states)
	}
}

func TestResolveEnablementKeepsRequiredModule(t *testing.T) {
	all := map[string]*Module{
		"base": enablementBase(),
		"mid":  {Name: "mid", Depends: []string{"base"}},
		"top":  {Name: "top", Depends: []string{"mid"}},
	}
	env := bootstrapEnv(t, all)
	if _, err := ResolveEnablement(env, all); err != nil {
		t.Fatal(err)
	}
	setModuleState(t, env, "mid", ModuleInstalled)
	setModuleState(t, env, "top", ModuleInstalled)
	setModuleState(t, env, "mid", ModuleToRemove) // still required by top

	boot2 := NewEnvironmentWithStore(env.Reg, env.Store)
	en, err := ResolveEnablement(boot2, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"base", "mid", "top"}; !reflect.DeepEqual(en.Active, want) {
		t.Fatalf("Active = %v, want %v", en.Active, want)
	}
	if len(en.Removed) != 0 {
		t.Fatalf("Removed = %v, want empty (mid is required)", en.Removed)
	}
	if got := moduleStates(boot2)["mid"]; got != ModuleInstalled {
		t.Fatalf("mid state = %q, want installed", got)
	}
}

func TestResolveEnablementUnknownRowsIgnored(t *testing.T) {
	all := map[string]*Module{"base": enablementBase()}
	env := bootstrapEnv(t, all)
	if _, err := ResolveEnablement(env, all); err != nil {
		t.Fatal(err)
	}
	// Simulate a database that also has rows from another branch's addons.
	if _, err := env.Create("ir.module.module", Attrs{"name": "ghost", "state": ModuleInstalled}); err != nil {
		t.Fatal(err)
	}
	boot2 := NewEnvironmentWithStore(env.Reg, env.Store)
	en, err := ResolveEnablement(boot2, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"base"}; !reflect.DeepEqual(en.Active, want) {
		t.Fatalf("Active = %v, want %v", en.Active, want)
	}
	if want := []string{"ghost"}; !reflect.DeepEqual(en.Unknown, want) {
		t.Fatalf("Unknown = %v, want %v", en.Unknown, want)
	}
	if got := moduleStates(boot2)["ghost"]; got != ModuleInstalled {
		t.Fatalf("ghost state = %q, want untouched installed", got)
	}
}

func TestResolveEnablementRequiresBase(t *testing.T) {
	// An env that can read ir.module.module, but no module named base.
	all := map[string]*Module{"other": {Name: "other"}}
	reg, err := LoadRegistry(map[string]*Module{"other": all["other"], "meta": enablementBase()}, []string{"meta"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveEnablement(NewEnvironment(reg), all); err == nil || !strings.Contains(err.Error(), "base") {
		t.Fatalf("err = %v, want missing base error", err)
	}

	// All contains base, but the bootstrap env lacks the metadata model.
	reg2, err := LoadRegistry(map[string]*Module{"other": all["other"]}, []string{"other"})
	if err != nil {
		t.Fatal(err)
	}
	withBase := map[string]*Module{"other": all["other"], "base": enablementBase()}
	if _, err := ResolveEnablement(NewEnvironment(reg2), withBase); err == nil || !strings.Contains(err.Error(), "ir.module.module") {
		t.Fatalf("err = %v, want missing ir.module.module error", err)
	}
}

func TestRegistryAvailableIncludesDisabledModules(t *testing.T) {
	all := map[string]*Module{
		"base": enablementBase(),
		"blog": {Name: "blog", Depends: []string{"base"}},
		"shop": {Name: "shop", Depends: []string{"blog"}},
	}
	reg, err := LoadRegistry(all, []string{"base"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"base"}; !reflect.DeepEqual(reg.Loaded, want) {
		t.Fatalf("Loaded = %v, want %v", reg.Loaded, want)
	}
	if got := reg.Available["shop"]; !reflect.DeepEqual(got, []string{"blog"}) {
		t.Fatalf("Available[shop] = %v, want [blog]", got)
	}
	if _, loaded := reg.Models["shop"]; loaded {
		t.Fatal("disabled module shop must not be composed")
	}
}

func TestRegisterSeed(t *testing.T) {
	if SeedFor("no-such-seed-module") != nil {
		t.Fatal("SeedFor on unknown module must return nil")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("RegisterSeed(nil) must panic")
			}
		}()
		RegisterSeed("nilseed", nil)
	}()
	called := false
	RegisterSeed("seedtest", func(*Env) error { called = true; return nil })
	fn := SeedFor("seedtest")
	if fn == nil {
		t.Fatal("SeedFor(seedtest) = nil after RegisterSeed")
	}
	if err := fn(nil); err != nil || !called {
		t.Fatalf("seed call err=%v called=%v", err, called)
	}
}

// TestResolveEnablementRemovesModuleData: disabling a module at boot removes
// the records its ir.model.data identifiers own, leaves records shared with
// another module's identifiers untouched, and drops the module's identifiers.
func TestResolveEnablementRemovesModuleData(t *testing.T) {
	all := map[string]*Module{
		"base": enablementBase(),
		"blog": {Name: "blog", Depends: []string{"base"}, Models: []ModelDef{{
			Name: "blog.post", Fields: []FieldDef{{Name: "name", Type: "char"}},
		}}},
	}
	store := NewMemoryStore()
	full, err := LoadRegistry(all, []string{"base", "blog"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironmentWithStore(full, store)
	if _, err := ResolveEnablement(env, all); err != nil {
		t.Fatal(err)
	}
	setModuleState(t, env, "blog", ModuleInstalled)

	owned, err := env.Create("blog.post", Attrs{"name": "Owned"})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := env.Create("blog.post", Attrs{"name": "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("blog", "post_owned", "blog.post", owned, false); err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("blog", "post_shared", "blog.post", shared, false); err != nil {
		t.Fatal(err)
	}
	if err := env.SetXMLID("base", "adopted_post", "blog.post", shared, true); err != nil {
		t.Fatal(err)
	}
	setModuleState(t, env, "blog", ModuleToRemove)

	// Next boot: base-only bootstrap env reconciles and applies the removal.
	boot := NewEnvironmentWithStore(env.Reg, store)
	en, err := ResolveEnablement(boot, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"blog"}; !reflect.DeepEqual(en.Removed, want) {
		t.Fatalf("Removed = %v, want %v", en.Removed, want)
	}
	if _, exists := store.Get("blog.post", owned); exists {
		t.Fatal("record owned solely by the disabled module was not removed")
	}
	if _, exists := store.Get("blog.post", shared); !exists {
		t.Fatal("record also referenced by base.adopted_post must survive")
	}
	if _, ok := boot.LookupXMLID("blog.post_owned"); ok {
		t.Fatal("disabled module xmlid post_owned was not removed")
	}
	if _, ok := boot.LookupXMLID("blog.post_shared"); ok {
		t.Fatal("disabled module xmlid post_shared was not removed")
	}
	if _, ok := boot.LookupXMLID("base.adopted_post"); !ok {
		t.Fatal("base.adopted_post must survive module removal")
	}
	if got := moduleStates(boot)["blog"]; got != ModuleUninstalled {
		t.Fatalf("blog state = %q, want uninstalled", got)
	}
}

// TestResolveEnablementCleanupUnlinksDelegates: removing a module unlinks
// its xmlid-owned records through the ORM, so records kept alive only as a
// _inherits delegate of a removed host are removed too (raw store deletion
// would leave the delegate behind).
func TestResolveEnablementCleanupUnlinksDelegates(t *testing.T) {
	shop := &Module{Name: "shop", Depends: []string{"base"}, Models: []ModelDef{
		{Name: "shop.partner", Fields: []FieldDef{{Name: "name", Type: "char"}}},
		{Name: "shop.item", Delegates: map[string]string{"shop.partner": "partner_id"}},
	}}
	all := map[string]*Module{"base": enablementBase(), "shop": shop}
	store := NewMemoryStore()
	full, err := LoadRegistry(all, []string{"base", "shop"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironmentWithStore(full, store)
	if _, err := ResolveEnablement(env, all); err != nil {
		t.Fatal(err)
	}
	setModuleState(t, env, "shop", ModuleInstalled)

	itemID, err := env.Create("shop.item", Attrs{"name": "Widget"})
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := store.Get("shop.item", itemID)
	partnerID, _ := ToInt(rec["partner_id"])
	if partnerID == 0 {
		t.Fatalf("created shop.item has no delegate partner: %v", rec)
	}
	if err := env.SetXMLID("shop", "item_widget", "shop.item", itemID, false); err != nil {
		t.Fatal(err)
	}
	setModuleState(t, env, "shop", ModuleToRemove)

	bootReg, err := LoadRegistry(all, []string{"base"})
	if err != nil {
		t.Fatal(err)
	}
	boot := NewEnvironmentWithStore(bootReg, store)
	if _, err := ResolveEnablement(boot, all); err != nil {
		t.Fatal(err)
	}
	if _, exists := store.Get("shop.item", itemID); exists {
		t.Fatal("owned shop.item survived module removal")
	}
	if _, exists := store.Get("shop.partner", partnerID); exists {
		t.Fatalf("delegate shop.partner#%d leaked after host unlink", partnerID)
	}
}
