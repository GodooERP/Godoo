package webroutes

import (
	"fmt"
	"testing"
)

func TestWebSearchReadAndWebSave(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)

	// web_search_read with nested many2one specification.
	result, _ := callKW(t, mux, cookie, "res.users", "web_search_read",
		`[[["login","=","admin"]],{"login":{},"name":{},"company_id":{"fields":{"name":{},"display_name":{}}}}]`,
		`{"limit":10,"offset":0}`)
	res := result.(map[string]any)
	records := res["records"].([]any)
	if len(records) != 1 {
		t.Fatalf("web_search_read records = %v", records)
	}
	rec := records[0].(map[string]any)
	if rec["login"] != "admin" {
		t.Fatalf("login = %v", rec["login"])
	}
	company, ok := rec["company_id"].(map[string]any)
	if !ok || company["name"] != "My Company" || company["display_name"] != "My Company" {
		t.Fatalf("nested company_id = %#v", rec["company_id"])
	}
	if _, leaked := rec["password"]; leaked {
		t.Fatal("password must not leak")
	}

	// web_read with scalar spec.
	result, _ = callKW(t, mux, cookie, "res.users", "web_read",
		`[[1001],{"name":{}}]`, "{}")
	// ids in memory store start at 1001 for first model; fetch real id first.
	if len(result.([]any)) == 0 {
		result2, _ := callKW(t, mux, cookie, "res.users", "web_search_read",
			`[[],{"id":{}}]`, "{}")
		recs := result2.(map[string]any)["records"].([]any)
		realID := int(recs[0].(map[string]any)["id"].(float64))
		result, _ = callKW(t, mux, cookie, "res.users", "web_read",
			fmt.Sprintf(`[[%d],{"name":{}}]`, realID), "{}")
	}

	// web_save create (empty ids) then write via web_save_multi.
	result, _ = callKW(t, mux, cookie, "res.company", "web_save",
		`[[],{"name":"WebCo"},{"name":{}}]`, "{}")
	created := result.([]any)[0].(map[string]any)
	companyID := int(created["id"].(float64))
	if created["name"] != "WebCo" {
		t.Fatalf("web_save create = %v", created)
	}
	result, _ = callKW(t, mux, cookie, "res.company", "web_save_multi",
		fmt.Sprintf(`[[%d],[{"name":"WebCo2"}],{"name":{}}]`, companyID), "{}")
	if result.([]any)[0].(map[string]any)["name"] != "WebCo2" {
		t.Fatalf("web_save_multi = %v", result)
	}

	// kwargs form (OWL orm service): args=[], kwargs={specification,...}
	result, _ = callKW(t, mux, cookie, "res.company", "web_search_read",
		`[]`, `{"specification":{"name":{}},"domain":[],"limit":10,"offset":0}`)
	kwRecs := result.(map[string]any)["records"].([]any)
	found := false
	for _, r := range kwRecs {
		if r.(map[string]any)["name"] == "WebCo2" {
			found = true
		}
	}
	if !found {
		t.Fatalf("kwargs web_search_read must return named records: %v", kwRecs)
	}

	// web_name_search with display_name-only spec.
	result, _ = callKW(t, mux, cookie, "res.company", "web_name_search",
		`["webco",{"display_name":{}}]`, `{"limit":10}`)
	hits := result.([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["display_name"] != "WebCo2" {
		t.Fatalf("web_name_search = %v", hits)
	}

	// Audit fields are implicitly present on every model (OWL form specs
	// request write_date).
	result, _ = callKW(t, mux, cookie, "res.users", "web_read",
		`[[1001],{"name":{},"write_date":{},"create_date":{},"create_uid":{},"write_uid":{}}]`, "{}")
	auditRec := result.([]any)[0].(map[string]any)
	if _, ok := auditRec["write_date"]; !ok {
		t.Fatalf("web_read must include write_date: %v", auditRec)
	}
	if _, ok := auditRec["create_uid"]; !ok {
		t.Fatalf("web_read must include create_uid: %v", auditRec)
	}

	// name_create.
	result, _ = callKW(t, mux, cookie, "res.company", "name_create",
		`["NamedCo"]`, "{}")
	pair := result.([]any)
	if pair[1] != "NamedCo" {
		t.Fatalf("name_create = %v", pair)
	}
}
