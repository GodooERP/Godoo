package orm

import (
	"os"
	"path/filepath"
	"testing"
)

// TestBuilderDSL exercises the orm-godoo builder style: Define/Fields with
// per-record Rec computes, Check constraints, and Transition actions.
func TestBuilderDSL(t *testing.T) {
	mod := Addon("bdsl", nil,
		Define("b.project").Fields(
			Str("name").Required(),
			Many("task_ids", "b.task", "project_id"),
			Whole("task_count").Computed(func(r Rec) any { return len(r.Rel("task_ids")) }, "task_ids"),
			Number("total_estimate").Computed(func(r Rec) any { return Sum(r.Rel("task_ids"), "estimate") }, "task_ids.estimate"),
			Pick("state", "open", "done").Default("open"),
		).Transition("action_done", "done", "open"),
		Define("b.task").Fields(
			Str("name").Required(),
			Ref("project_id", "b.project"),
			Number("estimate").Default(0.0),
		).Check(func(r Rec) error {
			if r.Str("name") == "" {
				return NewUserError("task #%d: name cannot be blank", r.ID)
			}
			return nil
		}, "name"),
	)
	reg, err := LoadRegistry(map[string]*Module{"bdsl": mod}, []string{"bdsl"})
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnvironment(reg)
	proj, err := env.Create("b.project", Attrs{"name": "P"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Create("b.task", Attrs{"name": "T1", "project_id": proj, "estimate": 2.5}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("b.project", proj, "task_count"); got != 1 {
		t.Fatalf("task_count = %v, want 1", got)
	}
	if got := env.Read("b.project", proj, "total_estimate"); got != 2.5 {
		t.Fatalf("total_estimate = %v, want 2.5", got)
	}

	// Check constraint rejects a blank name at Flush.
	if _, err := env.Create("b.task", Attrs{"name": "", "project_id": proj}); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err == nil {
		t.Fatal("blank task name passed Flush, want constraint error")
	}

	// Transition moves open -> done once, then rejects a second call.
	if _, err := env.Invoke("b.project", []int{proj}, "action_done"); err != nil {
		t.Fatal(err)
	}
	if err := env.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := env.Read("b.project", proj, "state"); got != "done" {
		t.Fatalf("state = %v, want done", got)
	}
	if _, err := env.Invoke("b.project", []int{proj}, "action_done"); err == nil {
		t.Fatal("second action_done accepted, want Transition error")
	}
}

// TestDiscoverModules exercises manifest-based discovery: a registered
// factory is instantiated from manifest.json, dirs without one skipped.
func TestDiscoverModules(t *testing.T) {
	RegisterModule("discmod", func() *Module { return &Module{Name: "discmod"} })
	root := t.TempDir()
	dir := filepath.Join(root, "discaddon")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"discaddon","depends":[],"modules":["discmod"],"package":"example/discaddon"}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "nomanifest"), 0o755); err != nil {
		t.Fatal(err)
	}
	found, manifests, err := DiscoverModules(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found["discmod"] == nil {
		t.Fatalf("discovered = %v, want discmod only", found)
	}
	if len(manifests) != 1 || manifests[0].Name != "discaddon" {
		t.Fatalf("manifests = %v, want [discaddon]", manifests)
	}
}
