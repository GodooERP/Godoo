package webroutes

import (
	"testing"

	"godoo/internal/orm"
)

// Embedded relational archs (e.g. line_ids <list> in a form) require the
// comodel's fields in get_views' models aggregation, or OWL's arch
// parsers crash reading undefined.fields.
func TestGetViewsIncludesEmbeddedComodels(t *testing.T) {
	_, mux, cookie, newEnv := seedAndLogin(t)
	env := newEnv()
	if _, err := env.Create("ir.ui.view", orm.Attrs{
		"name": "test.author.form", "model": "test.author", "priority": 16,
		"arch_base": `<form><field name="name"/><field name="book_ids"><list><field name="title"/></list></field></form>`,
	}); err != nil {
		t.Fatal(err)
	}
	result, _ := callKW(t, mux, cookie, "test.author", "get_views",
		`[[[null,"form"]]]`, "{}")
	models := result.(map[string]any)["models"].(map[string]any)
	book, ok := models["test.book"].(map[string]any)
	if !ok {
		t.Fatalf("models missing test.book: %v", models)
	}
	fields, ok := book["fields"].(map[string]any)
	if !ok || fields["title"] == nil {
		t.Fatalf("test.book fields missing title: %v", book)
	}
	author, ok := models["test.author"].(map[string]any)
	if !ok || author["fields"].(map[string]any)["name"] == nil {
		t.Fatalf("models missing test.author fields: %v", models)
	}
}
