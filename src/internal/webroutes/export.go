package webroutes

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"godoo/internal/orm"
)

// Export endpoints used by the list-view export dialog and direct
// "Export All" download (Python web.controllers.export). A 404 here
// surfaces in OWL as "Connection lost".

func (s *Server) handleExportFormats(w http.ResponseWriter, r *http.Request) {
	req, ok := parseRPC(r)
	if !ok {
		writeRPCError(w, nil, "builtins.ValueError", "invalid JSON-RPC request")
		return
	}
	if _, _, _, authed := s.authedSession(r); !authed {
		writeRPCError(w, req.ID, "odoo.exceptions.AccessDenied", "Access Denied")
		return
	}
	writeRPCResult(w, req.ID, []any{
		map[string]any{"tag": "xlsx", "label": "XLSX", "error": nil},
		map[string]any{"tag": "csv", "label": "CSV"},
	})
}

type exportGetFieldsParams struct {
	Model           string         `json:"model"`
	Domain          []any          `json:"domain"`
	Prefix          string         `json:"prefix"`
	ParentName      string         `json:"parent_name"`
	ImportCompat    *bool          `json:"import_compat"`
	ParentFieldType string         `json:"parent_field_type"`
	ParentField     map[string]any `json:"parent_field"`
	Exclude         []string       `json:"exclude"`
}

func (s *Server) handleExportGetFields(w http.ResponseWriter, r *http.Request) {
	req, ok := parseRPC(r)
	if !ok {
		writeRPCError(w, nil, "builtins.ValueError", "invalid JSON-RPC request")
		return
	}
	_, _, uid, authed := s.authedSession(r)
	if !authed {
		writeRPCError(w, req.ID, "odoo.exceptions.AccessDenied", "Access Denied")
		return
	}
	var p exportGetFieldsParams
	if err := unmarshalParams(req.Params, &p); err != nil {
		writeRPCError(w, req.ID, "builtins.ValueError", err.Error())
		return
	}
	result, err := withEnvResult(s, uid, func(env *orm.Env) (any, error) {
		return s.exportGetFields(env, p)
	})
	if err != nil {
		writeRPCError(w, req.ID, "builtins.ValueError", err.Error())
		return
	}
	writeRPCResult(w, req.ID, result)
}

func copyFieldDef(def map[string]any) map[string]any {
	out := make(map[string]any, len(def))
	for k, v := range def {
		out[k] = v
	}
	return out
}

func (s *Server) exportGetFields(env *orm.Env, p exportGetFieldsParams) (any, error) {
	m := env.Reg.Models[p.Model]
	if m == nil {
		return nil, fmt.Errorf("unknown model %q", p.Model)
	}
	importCompat := p.ImportCompat == nil || *p.ImportCompat

	// Expanding a many2one offers exactly two subfields: External ID
	// ("<field>/id") and Name ("<field>/name"). The plain field itself
	// exports the display name by default; no other related fields.
	if p.ParentFieldType == "many2one" && p.Prefix != "" {
		result := []any{
			map[string]any{
				"id": p.Prefix + "/id", "string": p.ParentName + "/External ID",
				"value": p.Prefix + "/id", "children": false, "field_type": "integer",
				"required": false, "relation_field": nil, "default_export": false,
			},
		}
		recName := ""
		if _, has := m.Fields["name"]; has {
			recName = "name"
		} else if _, has := m.Fields["display_name"]; has {
			recName = "display_name"
		}
		if recName != "" {
			label := "Name"
			if def, ok := fieldsGet(env.Reg, p.Model)[recName].(map[string]any); ok {
				if s, ok := def["string"].(string); ok && s != "" {
					label = s
				}
			}
			result = append(result, map[string]any{
				"id": p.Prefix + "/" + recName, "string": p.ParentName + "/" + label,
				"value": p.Prefix + "/" + recName, "children": false, "field_type": "char",
				"required": false, "relation_field": nil, "default_export": false,
			})
		}
		return result, nil
	}

	fields := fieldsGet(env.Reg, p.Model)

	if importCompat && (p.ParentFieldType == "many2one" || p.ParentFieldType == "many2many") {
		recName := "id"
		if _, has := m.Fields["name"]; has {
			recName = "name"
		}
		narrowed := map[string]any{"id": fields["id"]}
		if def, ok := fields[recName]; ok {
			narrowed[recName] = def
		}
		fields = narrowed
	} else if idDef, ok := fields["id"].(map[string]any); ok {
		fields[".id"] = copyFieldDef(idDef)
	}
	if idDef, ok := fields["id"].(map[string]any); ok {
		cp := copyFieldDef(idDef)
		cp["string"] = "External ID"
		fields["id"] = cp
	}
	if len(p.ParentField) > 0 {
		pf := copyFieldDef(p.ParentField)
		pf["string"] = "External ID"
		if ft, ok := pf["field_type"].(string); ok && ft != "" {
			pf["type"] = ft
		}
		fields["id"] = pf
	}

	exclude := map[string]bool{}
	for _, fn := range p.Exclude {
		exclude[fn] = true
	}
	type entry struct {
		name string
		def  map[string]any
	}
	entries := []entry{}
	for fname, defAny := range fields {
		def, ok := defAny.(map[string]any)
		if !ok {
			continue
		}
		if importCompat && fname != "id" {
			if exclude[fname] {
				continue
			}
			if ro, _ := def["readonly"].(bool); ro {
				continue
			}
		}
		if fd := m.Fields[fname]; fd != nil {
			if ex, ok := fd.Attrs["exportable"].(bool); ok && !ex {
				continue
			}
		}
		entries = append(entries, entry{fname, def})
	}
	sort.Slice(entries, func(i, j int) bool {
		si, _ := entries[i].def["string"].(string)
		sj, _ := entries[j].def["string"].(string)
		return strings.ToLower(si) < strings.ToLower(sj)
	})

	result := make([]any, 0, len(entries))
	for _, e := range entries {
		ident := e.name
		if p.Prefix != "" {
			ident = p.Prefix + "/" + e.name
		}
		val := ident
		if e.name == "name" && importCompat && (p.ParentFieldType == "many2one" || p.ParentFieldType == "many2many") {
			val = p.Prefix
		}
		defStr, _ := e.def["string"].(string)
		name := defStr
		if p.ParentName != "" {
			name = p.ParentName + "/" + defStr
		}
		defaultExport := false
		if importCompat {
			if fd := m.Fields[e.name]; fd != nil {
				if v, ok := fd.Attrs["default_export_compatible"].(bool); ok {
					defaultExport = v
				}
			}
		}
		entry := map[string]any{
			"id":             ident,
			"string":         name,
			"value":          val,
			"children":       false,
			"field_type":     e.def["type"],
			"required":       e.def["required"],
			"relation_field": e.def["relation_field"],
			"default_export": defaultExport,
		}
		// Export deals only with the current model's own fields.
		// A many2one is a leaf by default (exports its display name)
		// but may be expanded to External ID / Name subfields only.
		if fd := m.Fields[e.name]; fd != nil && fd.Type == "many2one" {
			if rel, ok := e.def["relation"].(string); ok && rel != "" {
				entry["value"] = val + "/name"
				entry["children"] = true
				entry["params"] = map[string]any{
					"model":        rel,
					"prefix":       ident,
					"name":         defStr,
					"parent_field": e.def,
				}
			}
		}
		result = append(result, entry)
	}
	return result, nil
}

func (s *Server) handleExportNamelist(w http.ResponseWriter, r *http.Request) {
	req, ok := parseRPC(r)
	if !ok {
		writeRPCError(w, nil, "builtins.ValueError", "invalid JSON-RPC request")
		return
	}
	_, _, uid, authed := s.authedSession(r)
	if !authed {
		writeRPCError(w, req.ID, "odoo.exceptions.AccessDenied", "Access Denied")
		return
	}
	var p struct {
		Model    string  `json:"model"`
		ExportID float64 `json:"export_id"`
	}
	if err := unmarshalParams(req.Params, &p); err != nil {
		writeRPCError(w, req.ID, "builtins.ValueError", err.Error())
		return
	}
	result, err := withEnvResult(s, uid, func(env *orm.Env) (any, error) {
		return s.exportNamelist(env, p.Model, int(p.ExportID))
	})
	if err != nil {
		writeRPCError(w, req.ID, "builtins.ValueError", err.Error())
		return
	}
	writeRPCResult(w, req.ID, result)
}

func (s *Server) exportNamelist(env *orm.Env, model string, exportID int) (any, error) {
	if env.Reg.Models[model] == nil {
		return nil, fmt.Errorf("unknown model %q", model)
	}
	expRec, _ := env.Store.Get("ir.exports", exportID)
	ids := orm.NormalizeIDs(expRec["export_fields"])
	names := make([]string, 0, len(ids))
	for _, lid := range ids {
		if rec, ok := env.Store.Get("ir.exports.line", lid); ok {
			if n, ok := rec["name"].(string); ok && n != "" {
				names = append(names, n)
			}
		}
	}
	return exportFieldsInfo(env, model, names), nil
}

func exportFieldsInfo(env *orm.Env, model string, names []string) []any {
	out := []any{}
	fields := fieldsGet(env.Reg, model)
	for _, name := range names {
		// Current model's own fields only: a saved subfield path
		// collapses to its first segment, except many2one/id|name
		// which stay distinct (External ID vs Name).
		parts := strings.Split(name, "/")
		base := parts[0]
		def, ok := fields[base].(map[string]any)
		if !ok {
			continue
		}
		if len(parts) == 2 && def["type"] == "many2one" && (parts[1] == "id" || parts[1] == "name" || parts[1] == "display_name") {
			suffix, ftype := "Name", "char"
			if parts[1] == "id" {
				suffix, ftype = "External ID", "integer"
			}
			defStr, _ := def["string"].(string)
			out = append(out, map[string]any{
				"id":         name,
				"string":     defStr + "/" + suffix,
				"field_type": ftype,
			})
			continue
		}
		out = append(out, map[string]any{
			"id":         base,
			"string":     def["string"],
			"field_type": def["type"],
		})
	}
	return out
}

type exportField struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Type  string `json:"type"`
}

type exportParams struct {
	Model        string          `json:"model"`
	Fields       []exportField   `json:"fields"`
	Domain       []any           `json:"domain"`
	IDs          json.RawMessage `json:"ids"`
	ImportCompat bool            `json:"import_compat"`
}

func exportFormValue(r *http.Request, key string) (string, error) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			return "", err
		}
		if vs := r.MultipartForm.Value[key]; len(vs) > 0 {
			return vs[0], nil
		}
		return "", nil
	}
	if err := r.ParseForm(); err != nil {
		return "", err
	}
	return r.Form.Get(key), nil
}

func (s *Server) handleExportDownload(w http.ResponseWriter, r *http.Request, format string) {
	_, _, uid, authed := s.authedSession(r)
	if !authed {
		writeDownloadError(w, http.StatusForbidden, "Access Denied")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	// OWL's download service posts multipart FormData (data/token/
	// csrf_token); ParseForm only surfaces url-encoded bodies, so
	// multipart values must come from ParseMultipartForm.
	data, err := exportFormValue(r, "data")
	if err != nil {
		writeDownloadError(w, http.StatusBadRequest, "bad form")
		return
	}
	if data == "" {
		writeDownloadError(w, http.StatusBadRequest, "missing data")
		return
	}
	var p exportParams
	if err := json.Unmarshal([]byte(data), &p); err != nil {
		writeDownloadError(w, http.StatusBadRequest, err.Error())
		return
	}
	if p.Model == "" || len(p.Fields) == 0 {
		writeDownloadError(w, http.StatusBadRequest, "export requires model and fields")
		return
	}
	filename, contentType, content, err := "", "", []byte(nil), error(nil)
	result, err := withEnvResult(s, uid, func(env *orm.Env) (any, error) {
		return s.buildExport(env, format, p)
	})
	if err != nil {
		writeDownloadError(w, http.StatusInternalServerError, err.Error())
		return
	}
	built := result.(exportResult)
	filename, contentType, content = built.filename, built.contentType, built.content
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content)
}

func writeDownloadError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code":    0,
		"message": "Odoo Server Error",
		"data": map[string]any{
			"name":      "builtins.ValueError",
			"message":   message,
			"arguments": []any{message},
			"context":   map[string]any{},
		},
	})
}

type exportResult struct {
	filename    string
	contentType string
	content     []byte
}

func (s *Server) buildExport(env *orm.Env, format string, p exportParams) (any, error) {
	m := env.Reg.Models[p.Model]
	if m == nil {
		return nil, fmt.Errorf("unknown model %q", p.Model)
	}
	var ids []int
	if len(p.IDs) > 0 && string(p.IDs) != "false" && string(p.IDs) != "null" {
		var raw any
		if err := json.Unmarshal(p.IDs, &raw); err != nil {
			return nil, err
		}
		var err error
		ids, err = argIDs(raw)
		if err != nil {
			return nil, err
		}
	} else {
		var err error
		ids, err = env.SearchDomain(p.Model, p.Domain)
		if err != nil {
			return nil, err
		}
	}

	headers := make([]string, len(p.Fields))
	for i, f := range p.Fields {
		if p.ImportCompat {
			headers[i] = f.Name
		} else if f.Label != "" {
			headers[i] = strings.TrimSpace(f.Label)
		} else {
			headers[i] = f.Name
		}
	}

	var rows [][]any
	for _, id := range ids {
		recRows := [][]any{{}}
		for _, f := range p.Fields {
			vals := exportValues(env, p.Model, id, strings.Split(f.Name, "/"))
			if len(vals) == 0 {
				vals = []any{""}
			}
			next := make([][]any, 0, len(recRows)*len(vals))
			for _, row := range recRows {
				for _, v := range vals {
					nr := make([]any, len(row), len(row)+1)
					copy(nr, row)
					next = append(next, append(nr, v))
				}
			}
			recRows = next
		}
		rows = append(rows, recRows...)
	}

	switch format {
	case "csv":
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		_ = cw.Write(headers)
		for _, row := range rows {
			rec := make([]string, len(row))
			for i, v := range row {
				rec[i] = exportCSVCell(v)
			}
			_ = cw.Write(rec)
		}
		cw.Flush()
		return exportResult{exportFilename(env, p.Model) + ".csv", "text/csv;charset=utf8", buf.Bytes()}, nil
	default:
		return exportResult{exportFilename(env, p.Model) + ".xlsx",
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			buildXLSX(headers, rows)}, nil
	}
}

// ensureExportID returns the record's real xmlid (creating a synthetic
// __export__ one when missing, Python __ensure_xml_id__ semantics), or
// the numeric id when ir.model.data is not registered.
func ensureExportID(env *orm.Env, model string, id int) string {
	if xid, ok := env.EnsureXMLID(model, id); ok {
		return xid
	}
	return strconv.Itoa(id)
}

// exportValues resolves one export field on a record to one or more
// cell values. Only the current model's own fields are exported, with
// one exception for many2one: "<field>/id" exports the related record's
// External ID (real xmlid via EnsureXMLID), while the plain field and
// "<field>/name" export the display name by default. Other subfield
// paths truncate to the first segment, so export never traverses into
// related records beyond that. A terminal one2many/many2many yields one
// value per related record (rows expand cartesian-style).
func exportValues(env *orm.Env, model string, id int, segs []string) []any {
	if len(segs) == 0 {
		return []any{id}
	}
	seg := segs[0]
	if seg == ".id" {
		if len(segs) == 1 {
			return []any{id}
		}
		return exportValues(env, model, id, segs[1:])
	}
	if seg == "id" {
		if len(segs) == 1 {
			return []any{ensureExportID(env, model, id)}
		}
		return exportValues(env, model, id, segs[1:])
	}
	m := env.Reg.Models[model]
	if m == nil {
		return []any{""}
	}
	fd, ok := m.Fields[seg]
	if !ok {
		return []any{""}
	}
	rec, exists := env.Store.Get(model, id)
	if !exists {
		return []any{""}
	}
	raw := rec[seg]
	last := len(segs) == 1
	if len(segs) > 1 && fd.Type != "many2one" {
		// Non-many2one subfield paths truncate to the plain field.
		last = true
	}
	switch fd.Type {
	case "many2one":
		idx, ok := orm.ToInt(raw)
		if !ok || idx == 0 {
			return []any{""}
		}
		comodel, _ := fd.Attrs["comodel"].(string)
		// Default (plain field, /name, /display_name, or any other
		// subfield): the related record's display name. Only the
		// explicit /id subfield exports the External ID (real xmlid).
		if len(segs) > 1 && segs[1] == "id" {
			return []any{ensureExportID(env, comodel, idx)}
		}
		return []any{env.DisplayName(comodel, idx)}
	case "one2many":
		comodel, _ := fd.Attrs["comodel"].(string)
		inverse, _ := fd.Attrs["inverse"].(string)
		related := env.Search(comodel, inverse, id)
		if len(related) == 0 {
			return []any{""}
		}
		out := []any{}
		for _, rid := range related {
			if last {
				out = append(out, env.DisplayName(comodel, rid))
			} else {
				out = append(out, exportValues(env, comodel, rid, segs[1:])...)
			}
		}
		return out
	case "many2many":
		comodel, _ := fd.Attrs["comodel"].(string)
		related := orm.NormalizeIDs(raw)
		if len(related) == 0 {
			return []any{""}
		}
		out := []any{}
		for _, rid := range related {
			if last {
				out = append(out, env.DisplayName(comodel, rid))
			} else {
				out = append(out, exportValues(env, comodel, rid, segs[1:])...)
			}
		}
		return out
	default:
		if raw == nil {
			return []any{""}
		}
		return []any{raw}
	}
}

func exportCSVCell(v any) string {
	if s, ok := v.(string); ok && s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-') {
		s = "'" + s
	}
	return exportCellString(v)
}

func exportCellString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case bool:
		if !t {
			return ""
		}
		return "True"
	case string:
		return t
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		if b, ok := v.(bool); ok && !b {
			return ""
		}
		return fmt.Sprint(v)
	}
}

func exportFilename(env *orm.Env, model string) string {
	base := model
	if ids := env.Store.Search("ir.model", "model", model); len(ids) > 0 {
		if rec, ok := env.Store.Get("ir.model", ids[0]); ok {
			if n, ok := rec["name"].(string); ok && n != "" {
				base = n + " (" + model + ")"
			}
		}
	}
	replacer := strings.NewReplacer("/", " ", "\\", " ", "\"", "", "*", "", "?", "", "<", "", ">", "", "|", "", ":", "")
	return strings.TrimSpace(replacer.Replace(base))
}

func columnLetters(n int) string {
	letters := ""
	for n >= 0 {
		letters = string(rune('A'+n%26)) + letters
		n = n/26 - 1
	}
	return letters
}

func buildXLSX(headers []string, rows [][]any) []byte {
	var sheet bytes.Buffer
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	writeRow := func(rowIdx int, cells []any) {
		fmt.Fprintf(&sheet, `<row r="%d">`, rowIdx+1)
		for colIdx, v := range cells {
			ref := columnLetters(colIdx) + strconv.Itoa(rowIdx+1)
			switch t := v.(type) {
			case nil:
				continue
			case bool:
				if t {
					fmt.Fprintf(&sheet, `<c r="%s" t="b"><v>1</v></c>`, ref)
				}
			case string:
				if t == "" {
					continue
				}
				sheet.WriteString(`<c r="` + ref + `" t="inlineStr"><is><t>`)
				_ = xml.EscapeText(&sheet, []byte(t))
				sheet.WriteString(`</t></is></c>`)
			case int:
				fmt.Fprintf(&sheet, `<c r="%s"><v>%d</v></c>`, ref, t)
			case int64:
				fmt.Fprintf(&sheet, `<c r="%s"><v>%d</v></c>`, ref, t)
			case float64:
				fmt.Fprintf(&sheet, `<c r="%s"><v>%s</v></c>`, ref, strconv.FormatFloat(t, 'f', -1, 64))
			default:
				s := exportCellString(v)
				if s == "" {
					continue
				}
				sheet.WriteString(`<c r="` + ref + `" t="inlineStr"><is><t>`)
				_ = xml.EscapeText(&sheet, []byte(s))
				sheet.WriteString(`</t></is></c>`)
			}
		}
		sheet.WriteString(`</row>`)
	}
	headerCells := make([]any, len(headers))
	for i, h := range headers {
		headerCells[i] = h
	}
	writeRow(0, headerCells)
	for i, row := range rows {
		writeRow(i+1, row)
	}
	sheet.WriteString(`</sheetData></worksheet>`)

	parts := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
			`</Types>`,
		"_rels/.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
			`</Relationships>`,
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" ` +
			`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
			`<sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
			`</Relationships>`,
		"xl/worksheets/sheet1.xml": sheet.String(),
	}
	order := []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml"}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range order {
		w, err := zw.Create(name)
		if err != nil {
			continue
		}
		_, _ = w.Write([]byte(parts[name]))
	}
	_ = zw.Close()
	return buf.Bytes()
}
