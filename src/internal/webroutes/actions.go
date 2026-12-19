package webroutes

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"godoo/internal/orm"
)

// /web/action/load for ir.actions.act_window only, mirroring
// web/controllers/action.py + clean_action. Stored domain/context are
// Python-expression strings in Odoo; per project decision they are NOT
// evaluated — only empty values ("", "[]", "{}") are accepted, anything
// else is an explicit error (see AGENTS.md discussion gate).

func parseActionID(v any) (int, error) {
	switch t := v.(type) {
	case float64:
		return int(t), nil
	case string:
		s := strings.TrimSpace(t)
		s = strings.TrimPrefix(s, "/odoo/action-")
		s = strings.TrimPrefix(s, "action-")
		if i := strings.LastIndex(s, ","); i >= 0 {
			s = s[i+1:]
		}
		return strconv.Atoi(s)
	default:
		return 0, fmt.Errorf("invalid action_id %v", v)
	}
}

// resolveActionRef accepts numeric ids, "action-<id>" route segments,
// "model,id" refs, and stored path slugs (looked up in act_window.path).
func resolveActionRef(env *orm.Env, v any) (int, error) {
	if id, err := parseActionID(v); err == nil {
		return id, nil
	}
	if s, ok := v.(string); ok {
		slug := strings.Trim(strings.TrimSpace(s), "/")
		if ids := env.Store.Search("ir.actions.act_window", "path", slug); len(ids) > 0 {
			return ids[0], nil
		}
	}
	return 0, fmt.Errorf("invalid action_id %v", v)
}

// slugOrFalse returns the stored path slug or false (OWL derives
// "action-<id>" itself when the slug is empty).
func slugOrFalse(rec orm.Attrs) any {
	if slug := strField(rec, "path"); slug != "" {
		return slug
	}
	return false
}

func strField(rec orm.Attrs, key string) string {
	s, _ := rec[key].(string)
	return s
}

func (s *Server) loadActionDict(env *orm.Env, actionID int, reqContext map[string]any) (map[string]any, error) {
	rec, ok := env.Store.Get("ir.actions.act_window", actionID)
	if !ok {
		return nil, &rpcErr{"odoo.exceptions.UserError",
			fmt.Sprintf("The action “%d” does not exist.", actionID)}
	}
	resModel := strField(rec, "res_model")
	if resModel == "" || env.Reg.Models[resModel] == nil {
		return nil, &rpcErr{"odoo.exceptions.UserError",
			fmt.Sprintf("Invalid model name “%s” in action definition.", resModel)}
	}
	domainStr := strings.TrimSpace(strField(rec, "domain"))
	if domainStr != "" && domainStr != "[]" {
		return nil, &rpcErr{"odoo.exceptions.UserError",
			"Stored Python domain expressions in actions are not supported"}
	}
	contextStr := strings.TrimSpace(strField(rec, "context"))
	if contextStr != "" && contextStr != "{}" {
		return nil, &rpcErr{"odoo.exceptions.UserError",
			"Stored Python context expressions in actions are not supported"}
	}
	name := strField(rec, "name")
	if name == "" {
		name = resModel
	}
	viewMode := strField(rec, "view_mode")
	if viewMode == "" {
		viewMode = "list,form"
	}
	limit, _ := orm.ToInt(rec["limit"])
	if limit == 0 {
		limit = 80
	}
	target := strField(rec, "target")
	if target == "" {
		target = "current"
	}

	// views: [view_id-or-false, mode] pairs; seeded default view per mode.
	type viewCand struct {
		id, prio int
	}
	var views []any
	for _, mode := range strings.Split(viewMode, ",") {
		mode = strings.TrimSpace(mode)
		if mode == "" {
			continue
		}
		wantType := mode
		if wantType == "tree" {
			wantType = "list"
		}
		var cands []viewCand
		for vid, vrec := range env.Store.All("ir.ui.view") {
			if strField(vrec, "model") != resModel {
				continue
			}
			if parent, _ := orm.ToInt(vrec["inherit_id"]); parent != 0 {
				continue
			}
			if archRootType(strField(vrec, "arch_base")) != wantType {
				continue
			}
			prio, _ := orm.ToInt(vrec["priority"])
			cands = append(cands, viewCand{vid, prio})
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].prio != cands[j].prio {
				return cands[i].prio < cands[j].prio
			}
			return cands[i].id < cands[j].id
		})
		var viewID any = false
		if len(cands) > 0 {
			viewID = cands[0].id
		}
		views = append(views, []any{viewID, mode})
	}

	contextOut := map[string]any{}
	for k, v := range reqContext {
		contextOut[k] = v
	}
	var resID any = false
	if rid, _ := orm.ToInt(rec["res_id"]); rid != 0 {
		resID = rid
	}
	return map[string]any{
		"id": actionID, "type": "ir.actions.act_window",
		"name": name, "display_name": name,
		"res_model": resModel, "view_mode": viewMode, "views": views,
		"domain": []any{}, "context": contextOut,
		"target": target, "limit": limit, "help": strField(rec, "help"),
		"res_id": resID, "search_view_id": false, "filter": false,
		"cache": true, "mobile_view_mode": viewMode,
		"group_ids": []any{}, "embedded_action_ids": []any{},
		"path": slugOrFalse(rec),
	}, nil
}

type actionLoadParams struct {
	ActionID any            `json:"action_id"`
	Context  map[string]any `json:"context"`
}

func (s *Server) handleActionLoad(w http.ResponseWriter, r *http.Request) {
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
	var params actionLoadParams
	if err := unmarshalParams(req.Params, &params); err != nil {
		writeRPCError(w, req.ID, "builtins.ValueError", err.Error())
		return
	}
	result, err := withEnvResult(s, uid, func(env *orm.Env) (any, error) {
		actionID, err := resolveActionRef(env, params.ActionID)
		if err != nil {
			return nil, &rpcErr{"odoo.exceptions.UserError",
				fmt.Sprintf("The action “%v” does not exist.", params.ActionID)}
		}
		return s.loadActionDict(env, actionID, params.Context)
	})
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

func (s *Server) handleLoadBreadcrumbs(w http.ResponseWriter, r *http.Request) {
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
	var params struct {
		Actions []map[string]any `json:"actions"`
	}
	_ = unmarshalParams(req.Params, &params)

	result, err := withEnvResult(s, uid, func(env *orm.Env) (any, error) {
		out := []any{}
		for _, item := range params.Actions {
			entry := map[string]any{"display_name": nil}
			if actionRef, hasAction := item["action"]; hasAction && actionRef != nil {
				actionID, err := resolveActionRef(env, actionRef)
				if err != nil {
					entry = map[string]any{"error": "The action does not exist."}
					out = append(out, entry)
					continue
				}
				dict, err := s.loadActionDict(env, actionID, nil)
				if err != nil {
					msg := err.Error()
					if re, ok := err.(*rpcErr); ok {
						msg = re.msg
					}
					entry = map[string]any{"error": msg}
					out = append(out, entry)
					continue
				}
				resModel, _ := dict["res_model"].(string)
				switch resIDRaw := item["resId"].(type) {
				case string:
					if resIDRaw == "new" {
						entry = map[string]any{"display_name": "New"}
					} else {
						entry = map[string]any{"display_name": dict["display_name"]}
					}
				case float64:
					if int(resIDRaw) > 0 && resModel != "" {
						entry = map[string]any{"display_name": env.DisplayName(resModel, int(resIDRaw))}
					} else {
						entry = breadcrumbName(dict)
					}
				default:
					entry = breadcrumbName(dict)
				}
				out = append(out, entry)
				continue
			}
			if modelName, ok := item["model"].(string); ok && modelName != "" {
				if rid, ok := orm.ToInt(item["resId"]); ok && rid > 0 {
					entry = map[string]any{"display_name": env.DisplayName(modelName, rid)}
				} else {
					entry = map[string]any{"display_name": modelName}
				}
			}
			out = append(out, entry)
		}
		return out, nil
	})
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

func breadcrumbName(dict map[string]any) map[string]any {
	views, _ := dict["views"].([]any)
	hasNonForm := false
	for _, v := range views {
		pair, _ := v.([]any)
		if len(pair) == 2 {
			if mode, _ := pair[1].(string); mode != "form" && mode != "search" {
				hasNonForm = true
			}
		}
	}
	if hasNonForm {
		return map[string]any{"display_name": dict["display_name"]}
	}
	return map[string]any{"display_name": nil}
}
