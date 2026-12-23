package webroutes

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"godoo/internal/orm"
)

type menuRec struct {
	id       int
	name     string
	parent   int
	action   string
	sequence int
	webIcon  string
}

// buildWebMenus mirrors Odoo's load_web_menus output shape: a dict keyed
// by menu id (plus "root"), each entry carrying children/appID/action.
func buildWebMenus(env *orm.Env) map[string]any {
	var menus []menuRec
	for id, rec := range env.Store.All("ir.ui.menu") {
		name, _ := rec["name"].(string)
		parent, _ := orm.ToInt(rec["parent_id"])
		action, _ := rec["action"].(string)
		if menuTargetsDisabledModel(env, action) {
			continue
		}
		seq, _ := orm.ToInt(rec["sequence"])
		icon, _ := rec["web_icon"].(string)
		menus = append(menus, menuRec{id, name, parent, action, seq, icon})
	}
	sort.Slice(menus, func(i, j int) bool {
		if menus[i].sequence != menus[j].sequence {
			return menus[i].sequence < menus[j].sequence
		}
		return menus[i].id < menus[j].id
	})
	byID := map[int]menuRec{}
	children := map[int][]int{}
	var roots []int
	for _, m := range menus {
		byID[m.id] = m
		children[m.parent] = append(children[m.parent], m.id)
		if m.parent == 0 {
			roots = append(roots, m.id)
		}
	}
	appOf := func(id int) int {
		cur := id
		for {
			m, ok := byID[cur]
			if !ok || m.parent == 0 {
				return cur
			}
			cur = m.parent
		}
	}
	parseAction := func(s string) (string, int) {
		parts := strings.SplitN(s, ",", 2)
		if len(parts) != 2 {
			return "", 0
		}
		n, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
		return strings.TrimSpace(parts[0]), n
	}
	findAction := func(id int) (string, int) {
		cur := id
		for {
			m := byID[cur]
			if m.action != "" {
				return parseAction(m.action)
			}
			kids := children[cur]
			if len(kids) == 0 {
				return "", 0
			}
			cur = kids[0]
		}
	}
	// actionPath is the action's stored URL slug (path field), or false —
	// OWL builds /odoo/action-<id> itself when there is no slug.
	actionPathOf := func(model string, id int) any {
		if model == "" || id == 0 {
			return false
		}
		if rec, ok := env.Store.Get(model, id); ok {
			if slug, _ := rec["path"].(string); slug != "" {
				return slug
			}
		}
		return false
	}

	out := map[string]any{}
	rootChildren := []any{}
	for _, r := range roots {
		rootChildren = append(rootChildren, r)
	}
	out["root"] = map[string]any{
		"id": "root", "name": "root", "children": rootChildren,
		"appID": false, "xmlid": "", "actionID": false, "actionModel": false,
		"actionPath": false, "webIcon": nil, "webIconData": nil,
		"webIconDataMimetype": nil,
	}
	for _, m := range menus {
		appID := appOf(m.id)
		actionModel, actionID := parseAction(m.action)
		var actionModelAny any = false
		var actionIDAny any = false
		var actionPathAny any = false
		if m.id == appID {
			// App: action of first descendant (recursively) with one.
			actionModel, actionID = findAction(m.id)
			if actionModel != "" {
				actionModelAny, actionIDAny = actionModel, actionID
				actionPathAny = actionPathOf(actionModel, actionID)
			}
		} else if actionModel != "" {
			actionModelAny, actionIDAny = actionModel, actionID
			actionPathAny = actionPathOf(actionModel, actionID)
		}
		icon := m.webIcon
		if m.id == appID && icon == "" {
			icon = "/web/static/img/default_icon_app.png"
		}
		kids := []any{}
		for _, k := range children[m.id] {
			kids = append(kids, k)
		}
		xmlid := ""
		if row, ok := env.XMLIDFor("ir.ui.menu", m.id); ok {
			xmlid = row.Full()
		}
		entry := map[string]any{
			"id": m.id, "name": m.name, "children": kids,
			"appID": appID, "xmlid": xmlid,
			"actionID": actionIDAny, "actionModel": actionModelAny,
			"actionPath": actionPathAny,
			"webIcon":    icon, "webIconData": nil, "webIconDataMimetype": nil,
		}
		out[strconv.Itoa(m.id)] = entry
	}
	return out
}

func (s *Server) handleLoadMenus(w http.ResponseWriter, r *http.Request) {
	if _, _, _, authed := s.authedSession(r); !authed {
		writeRPCError(w, nil, "odoo.exceptions.AccessDenied", "Access Denied")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(buildWebMenus(s.NewEnvironment()))
}

// menuTargetsDisabledModel reports whether a menu's action points at a model
// that is not composed into the registry because its module is disabled, so
// the menu is omitted until the module is enabled again.
func menuTargetsDisabledModel(env *orm.Env, action string) bool {
	parts := strings.SplitN(action, ",", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) != "ir.actions.act_window" {
		return false
	}
	id, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return false
	}
	rec, ok := env.Store.Get("ir.actions.act_window", id)
	if !ok {
		return false
	}
	model, _ := rec["res_model"].(string)
	return model != "" && env.Reg.Models[model] == nil
}

func (s *Server) handleWebManifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/manifest+json")
	_, _ = w.Write([]byte(`{"name":"Godoo","short_name":"Godoo","display":"standalone","start_url":"/web"}`))
}
