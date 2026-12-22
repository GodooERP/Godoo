package webroutes

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"godoo/internal/orm"
)

func exportRPC(t *testing.T, mux http.Handler, cookie *http.Cookie, path, params string) any {
	t.Helper()
	rec := rpc(mux, path, "call", params, []*http.Cookie{cookie})
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  map[string]any  `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("%s: %v (%s)", path, err, rec.Body.String())
	}
	if envelope.Error != nil {
		t.Fatalf("%s error: %s", path, rec.Body.String())
	}
	var result any
	_ = json.Unmarshal(envelope.Result, &result)
	return result
}

func TestExportFormatsAndGetFields(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)

	formats, _ := exportRPC(t, mux, cookie, "/web/export/formats", `{}`).([]any)
	if len(formats) != 2 {
		t.Fatalf("formats = %v, want xlsx+csv", formats)
	}
	first, _ := formats[0].(map[string]any)
	if first["tag"] != "xlsx" || first["label"] != "XLSX" {
		t.Fatalf("first format = %v", formats[0])
	}

	fields, _ := exportRPC(t, mux, cookie, "/web/export/get_fields",
		`{"model":"res.users","domain":[],"import_compat":false}`).([]any)
	var companyEntry, loginEntry map[string]any
	for _, f := range fields {
		entry, _ := f.(map[string]any)
		switch entry["id"] {
		case "company_id":
			companyEntry = entry
		case "login":
			loginEntry = entry
		}
	}
	if loginEntry == nil || loginEntry["children"] != false {
		t.Fatalf("login entry = %v", loginEntry)
	}
	// A many2one expands to External ID + Name subfields only; the
	// plain field entry defaults to the Name value. Other relational
	// fields stay leaves (current model's own fields only).
	if companyEntry == nil || companyEntry["children"] != true || companyEntry["value"] != "company_id/name" {
		t.Fatalf("company_id entry = %v", companyEntry)
	}
	cparams, _ := companyEntry["params"].(map[string]any)
	if cparams["model"] != "res.company" || cparams["prefix"] != "company_id" {
		t.Fatalf("company_id params = %v", cparams)
	}

	expanded, _ := exportRPC(t, mux, cookie, "/web/export/get_fields",
		`{"model":"res.company","domain":[],"import_compat":false,"parent_field_type":"many2one","parent_name":"Company","prefix":"company_id"}`).([]any)
	if len(expanded) != 2 {
		t.Fatalf("m2o expansion = %v, want External ID + Name", expanded)
	}
	extEntry, _ := expanded[0].(map[string]any)
	nameEntry, _ := expanded[1].(map[string]any)
	if extEntry["id"] != "company_id/id" || extEntry["string"] != "Company/External ID" {
		t.Fatalf("external id entry = %v", extEntry)
	}
	if nameEntry["id"] != "company_id/name" {
		t.Fatalf("name entry = %v", nameEntry)
	}
}

func TestExportDownloadCSVAndXLSX(t *testing.T) {
	_, mux, cookie, _ := seedAndLogin(t)
	payload, _ := json.Marshal(map[string]any{
		"model":         "res.users",
		"import_compat": false,
		"domain":        []any{},
		"ids":           false,
		"fields": []map[string]any{
			{"name": "login", "label": "Login"},
			{"name": "name", "label": "Name"},
			{"name": "company_id/name", "label": "Company"},
		},
	})

	rec := doReq(mux, "POST", "/web/export/csv", url.Values{"data": {string(payload)}}, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("csv export = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "res.users.csv") {
		t.Fatalf("csv disposition = %q", rec.Header().Get("Content-Disposition"))
	}
	body := rec.Body.String()
	for _, want := range []string{"Login", "Name", "Company", "admin", "Administrator", "My Company"} {
		if !strings.Contains(body, want) {
			t.Fatalf("csv body missing %q:\n%s", want, body)
		}
	}

	// "<m2o>/id" exports the real xmlid (synthetic __export__ one for
	// the seeded company, which has no data-file xmlid registered in
	// this test registry beyond main_company… seeded by SeedAdmin, so
	// base.main_company must win), not the display name.
	idPayload, _ := json.Marshal(map[string]any{
		"model":         "res.users",
		"import_compat": false,
		"domain":        []any{},
		"ids":           false,
		"fields": []map[string]any{
			{"name": "company_id/id", "label": "Company External ID"},
			{"name": "company_id", "label": "Company"},
			{"name": "id", "label": "External ID"},
			{"name": ".id", "label": "DB ID"},
		},
	})
	rec = doReq(mux, "POST", "/web/export/csv", url.Values{"data": {string(idPayload)}}, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("csv external-id export = %d: %s", rec.Code, rec.Body.String())
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("csv external-id body = %q, want header+1 row", rec.Body.String())
	}
	cells := strings.Split(lines[1], ",")
	if len(cells) != 4 || cells[0] != "base.main_company" || cells[1] != "My Company" || !regexp.MustCompile(`^base\.user_admin$`).MatchString(cells[2]) || cells[3] != "1001" {
		t.Fatalf("csv external-id row = %v, want base.main_company,My Company,base.user_admin,1001", cells)
	}
	// Second export returns the same xmlids (persisted, not regenerated).
	rec = doReq(mux, "POST", "/web/export/csv", url.Values{"data": {string(idPayload)}}, []*http.Cookie{cookie})
	if got := strings.Split(strings.TrimSpace(rec.Body.String()), "\n"); len(got) != 2 || got[1] != lines[1] {
		t.Fatalf("second external-id export = %q, want stable %q", rec.Body.String(), lines[1])
	}

	rec = doReq(mux, "POST", "/web/export/xlsx", url.Values{"data": {string(payload)}}, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("xlsx export = %d: %s", rec.Code, rec.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("xlsx is not a zip: %v", err)
	}
	// The OWL download service posts multipart FormData (data/token/
	// csrf_token), not url-encoded form — cover that encoding too.
	var mbuf bytes.Buffer
	mw := multipart.NewWriter(&mbuf)
	_ = mw.WriteField("data", string(payload))
	_ = mw.WriteField("token", "dummy-because-api-expects-one")
	_ = mw.WriteField("csrf_token", "x")
	_ = mw.Close()
	mreq := httptest.NewRequest("POST", "/web/export/xlsx", &mbuf)
	mreq.Header.Set("Content-Type", mw.FormDataContentType())
	mreq.AddCookie(cookie)
	mrec := httptest.NewRecorder()
	mux.ServeHTTP(mrec, mreq)
	if mrec.Code != http.StatusOK {
		t.Fatalf("multipart xlsx export = %d: %s", mrec.Code, mrec.Body.String())
	}
	if _, err := zip.NewReader(bytes.NewReader(mrec.Body.Bytes()), int64(mrec.Body.Len())); err != nil {
		t.Fatalf("multipart xlsx is not a zip: %v", err)
	}

	var sheet string
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(rc)
			_ = rc.Close()
			sheet = string(raw)
		}
	}
	for _, want := range []string{"Administrator", "My Company", "Login"} {
		if !strings.Contains(sheet, want) {
			t.Fatalf("xlsx sheet missing %q:\n%s", want, sheet)
		}
	}
}

func TestExportNamelistSavedTemplate(t *testing.T) {
	_, mux, cookie, newEnv := seedAndLogin(t)
	env := newEnv()
	lineID, err := env.Create("ir.exports.line", orm.Attrs{"name": "login"})
	if err != nil {
		t.Fatal(err)
	}
	exportID, err := env.Create("ir.exports", orm.Attrs{
		"name": "My export", "resource": "res.users",
		"export_fields": []int{lineID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The dialog lists saved templates via search_read on ir.exports.
	found, _ := callKW(t, mux, cookie, "ir.exports", "search_read",
		`[[["resource","=","res.users"]]]`, `{"fields":["name"]}`)
	if rows, ok := found.([]any); !ok || len(rows) != 1 {
		t.Fatalf("ir.exports search_read = %v", found)
	}

	result := exportRPC(t, mux, cookie, "/web/export/namelist",
		`{"model":"res.users","export_id":`+strconv.Itoa(exportID)+`}`)
	entries, _ := result.([]any)
	if len(entries) != 1 {
		t.Fatalf("namelist = %v", result)
	}
	entry, _ := entries[0].(map[string]any)
	if entry["id"] != "login" {
		t.Fatalf("namelist entry = %v", entry)
	}
}
