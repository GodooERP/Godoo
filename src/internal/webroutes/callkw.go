package webroutes

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"godoo/internal/orm"
)

// call_kw dispatch (framework phase): search/search_read/read/create/
// write/unlink/fields_get/name_get/name_search/default_get/onchange/
// get_views/load_menus/copy + registry custom methods. Relational
// commands (0-6) are applied for one2many (via inverse) and many2many
// (stored id lists). ACL/record-rule enforcement arrives in Phase 5.

type rpcErr struct {
	name string
	msg  string
}

func (e *rpcErr) Error() string { return e.msg }

func withEnvResult(s *Server, uid int, fn func(env *orm.Env) (any, error)) (any, error) {
	if s.BeginTx != nil {
		env, commit, rollback, err := s.BeginTx()
		if err != nil {
			return nil, err
		}
		defer func() { _ = rollback() }() // no-op after successful commit
		env.UID = uid
		res, err := fn(env)
		if err != nil {
			return nil, err
		}
		if err := commit(); err != nil {
			return nil, err
		}
		return res, nil
	}
	env := s.NewEnvironment()
	env.UID = uid
	return fn(env)
}

type callKWParams struct {
	Model   string         `json:"model"`
	Method  string         `json:"method"`
	Args    []any          `json:"args"`
	Kwargs  map[string]any `json:"kwargs"`
	Context map[string]any `json:"context"`
}

func (s *Server) handleCallKW(w http.ResponseWriter, r *http.Request) {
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
	var params callKWParams
	if err := unmarshalParams(req.Params, &params); err != nil {
		writeRPCError(w, req.ID, "builtins.ValueError", err.Error())
		return
	}
	params.Kwargs = nonNilMap(params.Kwargs)
	// Path-style calls (/web/dataset/call_kw/<model>/<method>): fill any
	// model/method the body omitted from the URL path.
	if params.Model == "" || params.Method == "" {
		if parts := strings.SplitN(r.PathValue("rest"), "/", 2); len(parts) == 2 {
			if params.Model == "" {
				params.Model = parts[0]
			}
			if params.Method == "" {
				params.Method = parts[1]
			}
		}
	}

	result, err := withEnvResult(s, uid, func(env *orm.Env) (any, error) {
		return s.dispatchCallKW(env, params)
	})
	if err == nil && strings.HasPrefix(r.URL.Path, "/web/dataset/call_button") {
		// Mirror Python DataSet.call_button: clean_action on dict
		// results (fills views for act_window dicts), False otherwise.
		result, err = cleanCallButtonResult(result)
	}
	if err != nil {
		if re, ok := err.(*rpcErr); ok {
			writeRPCError(w, req.ID, re.name, re.msg)
			return
		}
		writeRPCError(w, req.ID, "builtins.ValueError", err.Error())
		return
	}
	writeRPCResult(w, req.ID, result)
}

// cleanCallButtonResult mirrors Python's clean_action for call_button
// dict results: default the action type, and generate "views" from
// view_mode/view_id for act_window dicts that lack it (the OWL action
// service unconditionally calls action.views.map(...)). Non-dict
// results become False, which the client treats as "close".
func cleanCallButtonResult(result any) (any, error) {
	action, ok := result.(map[string]any)
	if !ok {
		return false, nil
	}
	typ, _ := action["type"].(string)
	if typ == "" {
		action["type"] = "ir.actions.act_window_close"
		return action, nil
	}
	if typ != "ir.actions.act_window" {
		return action, nil
	}
	if views, ok := action["views"]; ok && views != nil {
		return action, nil
	}
	viewMode, _ := action["view_mode"].(string)
	if viewMode == "" {
		viewMode = "form"
	}
	var viewID any = false
	switch v := action["view_id"].(type) {
	case []any:
		if len(v) > 0 {
			viewID = v[0]
		}
	case int:
		if v != 0 {
			viewID = v
		}
	case int64:
		if v != 0 {
			viewID = v
		}
	case float64:
		if v != 0 {
			viewID = int(v)
		}
	}
	modes := strings.Split(viewMode, ",")
	if len(modes) > 1 {
		if viewID != false {
			return nil, &rpcErr{"builtins.ValueError",
				"Non-db action dictionaries should provide either multiple view modes or a single view mode and an optional view id."}
		}
		views := make([]any, 0, len(modes))
		for _, mode := range modes {
			views = append(views, []any{false, strings.TrimSpace(mode)})
		}
		action["views"] = views
		return action, nil
	}
	action["views"] = []any{[]any{viewID, strings.TrimSpace(modes[0])}}
	return action, nil
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func (s *Server) dispatchCallKW(env *orm.Env, p callKWParams) (any, error) {
	model := p.Model
	m := env.Reg.Models[model]
	if m == nil {
		return nil, &rpcErr{"odoo.exceptions.AccessError", fmt.Sprintf("model %q does not exist", model)}
	}
	switch p.Method {
	case "search":
		ids, err := s.searchIDs(env, model, p)
		if err != nil {
			return nil, err
		}
		return intsToAnys(ids), nil
	case "search_count":
		ids, err := env.SearchDomain(model, argDomain(firstArg(p.Args)))
		if err != nil {
			return nil, err
		}
		return len(ids), nil
	case "search_read":
		ids, err := s.searchIDs(env, model, p)
		if err != nil {
			return nil, err
		}
		return s.serializeRecords(env, model, ids, kwargFields(p.Kwargs))
	case "read":
		ids, err := argIDs(firstArg(p.Args))
		if err != nil {
			return nil, err
		}
		return s.serializeRecords(env, model, ids, kwargFields(p.Kwargs))
	case "create":
		return s.rpcCreate(env, model, firstArg(p.Args))
	case "write":
		if len(p.Args) < 2 {
			return nil, &rpcErr{"builtins.ValueError", "write expects (ids, vals)"}
		}
		ids, err := argIDs(p.Args[0])
		if err != nil {
			return nil, err
		}
		vals, err := argMap(p.Args[1])
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if err := s.writeRecord(env, model, id, vals); err != nil {
				return nil, err
			}
		}
		if err := env.Flush(); err != nil {
			return nil, err
		}
		return true, nil
	case "unlink":
		ids, err := argIDs(firstArg(p.Args))
		if err != nil {
			return nil, err
		}
		if err := env.Unlink(model, ids); err != nil {
			return nil, err
		}
		if err := env.Flush(); err != nil {
			return nil, err
		}
		return true, nil
	case "fields_get":
		return fieldsGet(env.Reg, model), nil
	case "name_get":
		ids, err := argIDs(firstArg(p.Args))
		if err != nil {
			return nil, err
		}
		return nameGetList(env, model, ids), nil
	case "name_search":
		return s.nameSearch(env, model, p)
	case "default_get":
		return s.defaultGet(env, model, p)
	case "onchange":
		return s.onchange(env, model, p)
	case "get_views":
		return s.rpcGetViews(env, model, p)
	case "load_menus":
		return buildWebMenus(env), nil
	case "copy":
		return s.rpcCopy(env, model, p)
	case "web_search_read":
		return s.rpcWebSearchRead(env, model, p)
	case "web_read_group":
		return s.rpcWebReadGroup(env, model, p)
	case "formatted_read_group":
		return s.rpcFormattedReadGroup(env, model, p)
	case "formatted_read_grouping_sets":
		return s.rpcFormattedReadGroupingSets(env, model, p)
	case "web_read":
		return s.rpcWebRead(env, model, p)
	case "web_save":
		return s.rpcWebSave(env, model, p)
	case "web_save_multi":
		return s.rpcWebSaveMulti(env, model, p)
	case "web_name_search":
		return s.rpcWebNameSearch(env, model, p)
	case "name_create":
		return s.rpcNameCreate(env, model, p)
	case "has_group":
		// args: [user_id-or-ids, group_ext_id]. No groups model yet
		// (ACLs deferred): the seeded admin is treated as superuser.
		uid := 0
		if len(p.Args) > 0 {
			if ids, err := argIDs(p.Args[0]); err == nil && len(ids) > 0 {
				uid = ids[0]
			}
		}
		if uid == 0 {
			return false, nil
		}
		user, ok := env.Store.Get("res.users", uid)
		if !ok {
			return false, nil
		}
		login, _ := user["login"].(string)
		return login == "admin", nil
	default:
		if methodExists(m, p.Method) {
			ids, rest := []int{}, p.Args
			if len(p.Args) > 0 {
				if parsed, err := argIDs(p.Args[0]); err == nil {
					ids = parsed
					rest = p.Args[1:]
				}
			}
			res, err := env.Invoke(model, ids, p.Method, anysToArgs(rest)...)
			if err != nil {
				return nil, err
			}
			if err := env.Flush(); err != nil {
				return nil, err
			}
			return res, nil
		}
		return nil, &rpcErr{"builtins.AttributeError",
			fmt.Sprintf("%s has no method %q", model, p.Method)}
	}
}

func methodExists(m *orm.Model, method string) bool {
	return len(m.MethodChain(method)) > 0
}

func anysToArgs(v []any) []any { return v }

// --- argument helpers (JSON-decoded values) ---

func firstArg(args []any) any {
	if len(args) == 0 {
		return nil
	}
	return args[0]
}

func argDomain(v any) []any {
	if v == nil {
		return nil
	}
	if arr, ok := v.([]any); ok {
		return arr
	}
	return nil
}

func argIDs(v any) ([]int, error) {
	switch t := v.(type) {
	case nil:
		return nil, nil
	case float64:
		return []int{int(t)}, nil
	case []any:
		out := make([]int, 0, len(t))
		for _, x := range t {
			out = append(out, int(orm.ToFloat(x)))
		}
		return out, nil
	case []int:
		return t, nil
	default:
		return nil, fmt.Errorf("expected record ids, got %T", v)
	}
}

func argMap(v any) (map[string]any, error) {
	if v == nil {
		return map[string]any{}, nil
	}
	if m, ok := v.(map[string]any); ok {
		return m, nil
	}
	return nil, fmt.Errorf("expected object, got %T", v)
}

func kwargFields(kwargs map[string]any) []string {
	raw, ok := kwargs["fields"]
	if !ok || raw == nil {
		return nil
	}
	if arr, ok := raw.([]any); ok {
		var out []string
		for _, x := range arr {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func kwargInt(kwargs map[string]any, key string, def int) int {
	if v, ok := kwargs[key]; ok && v != nil {
		return int(orm.ToFloat(v))
	}
	return def
}

func intsToAnys(ids []int) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

func (s *Server) searchIDs(env *orm.Env, model string, p callKWParams) ([]int, error) {
	ids, err := env.SearchDomain(model, argDomain(firstArg(p.Args)))
	if err != nil {
		return nil, err
	}
	order, _ := p.Kwargs["order"].(string)
	env.OrderIDs(model, ids, order)
	offset := kwargInt(p.Kwargs, "offset", 0)
	limit := kwargInt(p.Kwargs, "limit", 0)
	if offset > 0 {
		if offset >= len(ids) {
			return []int{}, nil
		}
		ids = ids[offset:]
	}
	if limit > 0 && limit < len(ids) {
		ids = ids[:limit]
	}
	return ids, nil
}

// --- serialization ---

func (s *Server) serializeRecords(env *orm.Env, model string, ids []int, fields []string) (any, error) {
	m := env.Reg.Models[model]
	if fields == nil || len(fields) == 0 {
		fields = m.FieldOrder()
	}
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		rec := map[string]any{"id": id}
		for _, f := range fields {
			if f == "password" {
				continue // never expose password hashes over RPC
			}
			v, err := env.FieldValue(model, id, f)
			if err != nil {
				return nil, err
			}
			rec[f] = v
		}
		out = append(out, rec)
	}
	return out, nil
}

func nameGetList(env *orm.Env, model string, ids []int) []any {
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, []any{id, env.DisplayName(model, id)})
	}
	return out
}

func (s *Server) nameSearch(env *orm.Env, model string, p callKWParams) (any, error) {
	name := ""
	if len(p.Args) > 0 {
		name, _ = p.Args[0].(string)
	}
	domain := argDomain(firstArg(p.Args))
	// name_search args: (name, args=domain, operator='ilike', limit=100);
	// domain usually arrives in kwargs or second arg — support both.
	if len(p.Args) > 1 {
		domain = argDomain(p.Args[1])
	}
	if d := argDomain(p.Kwargs["args"]); d != nil {
		domain = d
	}
	ids, err := env.SearchDomain(model, domain)
	if err != nil {
		return nil, err
	}
	limit := kwargInt(p.Kwargs, "limit", 100)
	if len(p.Args) > 3 {
		limit = int(orm.ToFloat(p.Args[3]))
	}
	var out []any
	for _, id := range ids {
		display := env.DisplayName(model, id)
		if name == "" || strings.Contains(strings.ToLower(display), strings.ToLower(name)) {
			out = append(out, []any{id, display})
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	if out == nil {
		out = []any{}
	}
	return out, nil
}

func fieldsGet(reg *orm.Registry, model string) map[string]any {
	out := map[string]any{}
	m := reg.Models[model]
	out["id"] = map[string]any{
		"name": "id", "type": "integer", "string": "ID", "help": "", "required": false,
		"readonly": true, "store": true, "domain": []any{},
	}
	for _, fn := range m.FieldOrder() {
		if fn == "password" {
			continue
		}
		fd := m.Fields[fn]
		def := map[string]any{
			// Python's field descriptions include "name" (see
			// _description_name); the web client relies on field.name
			// being set (e.g. kanban canMoveRecords grouping).
			"name": fn, "type": fd.Type, "string": fieldTitle(fn), "help": "",
			"required": false, "readonly": false, "store": true,
			"domain": []any{},
		}
		if v, ok := fd.Attrs["required"].(bool); ok {
			def["required"] = v
		}
		if v, ok := fd.Attrs["readonly"].(bool); ok {
			def["readonly"] = v
		}
		if v, ok := fd.Attrs["store"].(bool); ok {
			def["store"] = v
		}
		if v, ok := fd.Attrs["string"].(string); ok && v != "" {
			def["string"] = v
		}
		if v, ok := fd.Attrs["selection"]; ok {
			def["selection"] = selectionPairs(v)
		}
		if v, ok := fd.Attrs["comodel"].(string); ok {
			def["relation"] = v
		}
		if v, ok := fd.Attrs["depends"]; ok {
			def["depends"] = v
		}
		// Python numeric fields default to aggregator "sum" (see
		// _description_aggregator); pivot/graph measures are built from
		// fields carrying an aggregator.
		switch fd.Type {
		case "integer", "float", "monetary":
			def["aggregator"] = "sum"
		}
		if v, ok := fd.Attrs["aggregator"].(string); ok && v != "" {
			def["aggregator"] = v
		}
		// Python _description_groupable/_description_sortable shortcut:
		// stored column fields are groupable/sortable. The graph model
		// drops groupby fields whose groupable is falsy, so this must
		// default to true for stored fields.
		stored := true
		if v, ok := fd.Attrs["store"].(bool); ok && !v {
			stored = false
		}
		def["groupable"] = stored
		def["sortable"] = stored
		if v, ok := fd.Attrs["groupable"].(bool); ok {
			def["groupable"] = v
		}
		if v, ok := fd.Attrs["sortable"].(bool); ok {
			def["sortable"] = v
		}
		out[fn] = def
	}
	return out
}

// selectionPairs normalizes a selection attribute to Python's
// fields_get format: [[value, label], ...]. Plain []string values
// become [value, value] pairs.
func selectionPairs(v any) any {
	var out []any
	switch sel := v.(type) {
	case []string:
		for _, value := range sel {
			out = append(out, []any{value, value})
		}
	case []any:
		for _, entry := range sel {
			switch e := entry.(type) {
			case string:
				out = append(out, []any{e, e})
			case []any:
				out = append(out, e)
			}
		}
	default:
		return v
	}
	return out
}

func fieldTitle(field string) string {
	if field == "id" {
		return "ID"
	}
	words := strings.Split(field, "_")
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

func (s *Server) defaultGet(env *orm.Env, model string, p callKWParams) (any, error) {
	m := env.Reg.Models[model]
	fields, _ := argIDs(firstArg(p.Args)) // unused; fields are strings below
	_ = fields
	var names []string
	if arr, ok := firstArg(p.Args).([]any); ok {
		for _, x := range arr {
			if str, ok := x.(string); ok {
				names = append(names, str)
			}
		}
	}
	out := map[string]any{}
	for _, fn := range names {
		fd := m.Fields[fn]
		if fd == nil {
			continue
		}
		if d, ok := fd.Attrs["default"]; ok {
			if f, isFn := d.(orm.DefaultFn); isFn {
				out[fn] = f(env)
			} else {
				out[fn] = d
			}
		}
	}
	return out, nil
}

func (s *Server) onchange(env *orm.Env, model string, p callKWParams) (any, error) {
	// args: [ids, field_name, field_onchange, values]
	var values map[string]any
	var onChangeFields []string
	fieldName := ""
	var ids []int
	if len(p.Args) > 0 {
		ids, _ = argIDs(p.Args[0])
	}
	if len(p.Args) > 1 {
		fieldName, _ = p.Args[1].(string)
	}
	if len(p.Args) > 2 {
		if arr, ok := p.Args[2].([]any); ok {
			for _, x := range arr {
				if str, ok := x.(string); ok {
					onChangeFields = append(onChangeFields, str)
				}
			}
		}
	}
	if len(p.Args) > 3 {
		values, _ = argMap(p.Args[3])
	}
	out := map[string]any{}
	for _, fn := range onChangeFields {
		if v, ok := values[fn]; ok {
			out[fn] = v
		}
	}
	method := "onchange_" + fieldName
	if fieldName != "" && methodExists(env.Reg.Models[model], method) {
		if len(ids) == 0 {
			ids = []int{0}
		}
		res, err := env.Invoke(model, ids, method, values)
		if err != nil {
			return nil, err
		}
		if attrs, ok := res.(orm.Attrs); ok {
			for k, v := range attrs {
				out[k] = v
			}
		} else if mm, ok := res.(map[string]any); ok {
			for k, v := range mm {
				out[k] = v
			}
		}
	}
	return map[string]any{"value": out, "domain": map[string]any{}, "warning": map[string]any{}}, nil
}

func (s *Server) rpcCopy(env *orm.Env, model string, p callKWParams) (any, error) {
	id, err := argIDs(firstArg(p.Args))
	if err != nil || len(id) == 0 {
		return nil, &rpcErr{"builtins.ValueError", "copy expects a record id"}
	}
	rec, ok := env.Store.Get(model, id[0])
	if !ok {
		return nil, &rpcErr{"builtins.ValueError", fmt.Sprintf("%s#%d does not exist", model, id[0])}
	}
	m := env.Reg.Models[model]
	vals := map[string]any{}
	for _, fn := range m.FieldOrder() {
		if _, computed := m.Fields[fn].Attrs["compute"]; computed {
			continue
		}
		if v, present := rec[fn]; present {
			vals[fn] = v
		}
	}
	if n, ok := vals["name"].(string); ok {
		vals["name"] = n + " (copy)"
	}
	newID, err := s.createRecord(env, model, vals)
	if err != nil {
		return nil, err
	}
	if err := env.Flush(); err != nil {
		return nil, err
	}
	return newID, nil
}

// --- create/write with relational commands ---

func (s *Server) rpcCreate(env *orm.Env, model string, arg any) (any, error) {
	switch t := arg.(type) {
	case map[string]any:
		id, err := s.createRecord(env, model, t)
		if err != nil {
			return nil, err
		}
		if err := env.Flush(); err != nil {
			return nil, err
		}
		return id, nil
	case []any:
		var ids []int
		for _, item := range t {
			vals, err := argMap(item)
			if err != nil {
				return nil, err
			}
			id, err := s.createRecord(env, model, vals)
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		if err := env.Flush(); err != nil {
			return nil, err
		}
		return ids, nil
	default:
		return nil, &rpcErr{"builtins.ValueError", "create expects object or list of objects"}
	}
}

func m2oValue(v any) any {
	switch t := v.(type) {
	case nil:
		return 0
	case bool:
		if t {
			return 1
		}
		return 0
	case []any:
		if len(t) == 0 {
			return 0
		}
		return int(orm.ToFloat(t[0]))
	case float64:
		return int(t)
	default:
		return v
	}
}

type relOp struct {
	field string
	fd    *orm.Field
	cmds  []any
}

func (s *Server) splitVals(env *orm.Env, model string, vals map[string]any) (orm.Attrs, []relOp, []relOp, error) {
	m := env.Reg.Models[model]
	scalar := orm.Attrs{}
	var m2mOps, o2mOps []relOp
	for field, v := range vals {
		if field == "id" {
			continue
		}
		fd := m.Fields[field]
		if fd == nil {
			return nil, nil, nil, &rpcErr{"builtins.ValueError", fmt.Sprintf("%s has no field %q", model, field)}
		}
		switch fd.Type {
		case "many2one":
			scalar[field] = m2oValue(v)
		case "many2many":
			if cmds, ok := v.([]any); ok {
				m2mOps = append(m2mOps, relOp{field, fd, cmds})
			} else {
				scalar[field] = v
			}
		case "one2many":
			if cmds, ok := v.([]any); ok {
				o2mOps = append(o2mOps, relOp{field, fd, cmds})
			} else {
				scalar[field] = v
			}
		default:
			scalar[field] = v
		}
	}
	return scalar, m2mOps, o2mOps, nil
}

func (s *Server) createRecord(env *orm.Env, model string, vals map[string]any) (int, error) {
	scalar, m2mOps, o2mOps, err := s.splitVals(env, model, vals)
	if err != nil {
		return 0, err
	}
	id, err := env.Create(model, scalar)
	if err != nil {
		return 0, err
	}
	if err := s.applyRelOps(env, model, id, m2mOps, o2mOps); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *Server) writeRecord(env *orm.Env, model string, id int, vals map[string]any) error {
	scalar, m2mOps, o2mOps, err := s.splitVals(env, model, vals)
	if err != nil {
		return err
	}
	if len(scalar) > 0 {
		if err := env.Write(model, []int{id}, scalar); err != nil {
			return err
		}
	}
	return s.applyRelOps(env, model, id, m2mOps, o2mOps)
}

func (s *Server) applyRelOps(env *orm.Env, model string, id int, m2mOps, o2mOps []relOp) error {
	for _, op := range m2mOps {
		if err := s.applyM2M(env, model, id, op); err != nil {
			return err
		}
	}
	for _, op := range o2mOps {
		if err := s.applyO2M(env, model, id, op); err != nil {
			return err
		}
	}
	return nil
}

func parseCommands(cmds []any) ([][3]any, error) {
	var out [][3]any
	for _, c := range cmds {
		arr, ok := c.([]any)
		if !ok || len(arr) < 1 {
			return nil, fmt.Errorf("invalid x2many command %v", c)
		}
		var triple [3]any
		copy(triple[:], arr)
		out = append(out, triple)
	}
	return out, nil
}

func cmdIDs(v any) []int {
	ids, _ := argIDs(v)
	return ids
}

func (s *Server) applyM2M(env *orm.Env, model string, id int, op relOp) error {
	comodel, _ := op.fd.Attrs["comodel"].(string)
	rec, _ := env.Store.Get(model, id)
	list := orm.NormalizeIDs(rec[op.field])
	contains := func(x int) bool {
		for _, v := range list {
			if v == x {
				return true
			}
		}
		return false
	}
	remove := func(ids []int) {
		drop := map[int]bool{}
		for _, x := range ids {
			drop[x] = true
		}
		var kept []int
		for _, v := range list {
			if !drop[v] {
				kept = append(kept, v)
			}
		}
		list = kept
	}
	cmds, err := parseCommands(op.cmds)
	if err != nil {
		return err
	}
	for _, cmd := range cmds {
		switch int(orm.ToFloat(cmd[0])) {
		case 0:
			vals, err := argMap(cmd[2])
			if err != nil {
				return err
			}
			newID, err := s.createRecord(env, comodel, vals)
			if err != nil {
				return err
			}
			if !contains(newID) {
				list = append(list, newID)
			}
		case 1:
			vals, err := argMap(cmd[2])
			if err != nil {
				return err
			}
			for _, cid := range cmdIDs(cmd[1]) {
				if err := s.writeRecord(env, comodel, cid, vals); err != nil {
					return err
				}
			}
		case 2:
			ids := cmdIDs(cmd[1])
			if err := env.Unlink(comodel, ids); err != nil {
				return err
			}
			remove(ids)
		case 3:
			remove(cmdIDs(cmd[1]))
		case 4:
			for _, cid := range cmdIDs(cmd[1]) {
				if !contains(cid) {
					list = append(list, cid)
				}
			}
		case 5:
			list = []int{}
		case 6:
			list = cmdIDs(cmd[2])
		default:
			return fmt.Errorf("unsupported many2many command %v", cmd[0])
		}
	}
	sort.Ints(list)
	return env.Write(model, []int{id}, orm.Attrs{op.field: list})
}

func (s *Server) applyO2M(env *orm.Env, model string, id int, op relOp) error {
	comodel, _ := op.fd.Attrs["comodel"].(string)
	inverse, _ := op.fd.Attrs["inverse"].(string)
	cmds, err := parseCommands(op.cmds)
	if err != nil {
		return err
	}
	link := func(ids []int) error {
		if len(ids) == 0 {
			return nil
		}
		return env.Write(comodel, ids, orm.Attrs{inverse: id})
	}
	unlinkSet := func(ids []int) error {
		if len(ids) == 0 {
			return nil
		}
		return env.Write(comodel, ids, orm.Attrs{inverse: 0})
	}
	for _, cmd := range cmds {
		switch int(orm.ToFloat(cmd[0])) {
		case 0:
			vals, err := argMap(cmd[2])
			if err != nil {
				return err
			}
			vals[inverse] = id
			if _, err := s.createRecord(env, comodel, vals); err != nil {
				return err
			}
		case 1:
			vals, err := argMap(cmd[2])
			if err != nil {
				return err
			}
			for _, cid := range cmdIDs(cmd[1]) {
				if err := s.writeRecord(env, comodel, cid, vals); err != nil {
					return err
				}
			}
		case 2:
			if err := env.Unlink(comodel, cmdIDs(cmd[1])); err != nil {
				return err
			}
		case 3:
			if err := unlinkSet(cmdIDs(cmd[1])); err != nil {
				return err
			}
		case 4:
			if err := link(cmdIDs(cmd[1])); err != nil {
				return err
			}
		case 5:
			if err := unlinkSet(env.Search(comodel, inverse, id)); err != nil {
				return err
			}
		case 6:
			keep := map[int]bool{}
			for _, x := range cmdIDs(cmd[2]) {
				keep[x] = true
			}
			var drop []int
			for _, cid := range env.Search(comodel, inverse, id) {
				if !keep[cid] {
					drop = append(drop, cid)
				}
			}
			if err := unlinkSet(drop); err != nil {
				return err
			}
			if err := link(cmdIDs(cmd[2])); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported one2many command %v", cmd[0])
		}
	}
	return nil
}

// rpcGetViews parses get_views invocation: legacy args [[[id,type],...]]
// or OWL's kwargs form {views: [[id,type],...], options: {...}}.
func (s *Server) rpcGetViews(env *orm.Env, model string, p callKWParams) (any, error) {
	arg := firstArg(p.Args)
	if _, isList := arg.([]any); !isList {
		arg = p.Kwargs["views"]
	}
	options := specMap(p.Kwargs["options"])
	var reqs []viewRequest
	arr, ok := arg.([]any)
	if !ok {
		return nil, &rpcErr{"builtins.ValueError", "get_views expects a list of views"}
	}
	for _, item := range arr {
		switch t := item.(type) {
		case []any:
			vr := viewRequest{Type: "list"}
			if len(t) > 0 && t[0] != nil {
				vr.ID = int(orm.ToFloat(t[0]))
			}
			if len(t) > 1 {
				vr.Type, _ = t[1].(string)
			}
			reqs = append(reqs, vr)
		case map[string]any:
			vr := viewRequest{Type: "list"}
			if v, ok := t["view_id"]; ok && v != nil {
				vr.ID = int(orm.ToFloat(v))
			}
			if v, ok := t["id"]; ok && v != nil {
				vr.ID = int(orm.ToFloat(v))
			}
			if v, ok := t["view_type"].(string); ok {
				vr.Type = v
			}
			if v, ok := t["type"].(string); ok {
				vr.Type = v
			}
			reqs = append(reqs, vr)
		}
	}
	return getViews(env, model, reqs, options)
}
