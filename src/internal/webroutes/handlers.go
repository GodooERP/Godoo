package webroutes

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"godoo/internal/orm"
	"godoo/internal/session"
)

type loginPageData struct {
	Error    string
	Login    string
	Redirect string
	CSRF     string
	DBName   string
}

func (s *Server) renderLogin(w http.ResponseWriter, sess *session.Session, data loginPageData) {
	data.CSRF = sess.CSRF
	data.DBName = s.Cfg.DBName
	if data.Redirect == "" {
		data.Redirect = "/web"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
	_ = s.loginTmpl.Execute(w, data)
}

// ensureAnonSession returns the request's session, creating (and cooking)
// a fresh anonymous one when absent/expired.
func (s *Server) ensureAnonSession(w http.ResponseWriter, r *http.Request) *session.Session {
	if sess, ok := s.sessionFromRequest(r); ok {
		return sess
	}
	sess := s.Sessions.Create()
	s.setSessionCookie(w, sess)
	return sess
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	sess := s.ensureAnonSession(w, r)
	redirect := r.URL.Query().Get("redirect")
	if sess.UID != 0 && redirect != "" {
		http.Redirect(w, r, sanitizeRedirect(redirect), http.StatusSeeOther)
		return
	}
	login := r.URL.Query().Get("login")
	if login == "" {
		login = sess.AuthLogin
	}
	errMsg := ""
	if r.URL.Query().Get("error") == "access" {
		errMsg = "Only employees can access this database. Please contact the administrator."
	}
	s.renderLogin(w, sess, loginPageData{Error: errMsg, Login: login, Redirect: redirect})
}

func (s *Server) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	sess, hasSess := s.sessionFromRequest(r)
	token := r.Form.Get("csrf_token")
	csrfOK := false
	if hasSess && subtle.ConstantTimeCompare([]byte(token), []byte(sess.CSRF)) == 1 {
		csrfOK = true
	}
	if !csrfOK {
		if c, err := r.Cookie("csrf_token"); err == nil &&
			subtle.ConstantTimeCompare([]byte(token), []byte(c.Value)) == 1 {
			csrfOK = true
		}
	}
	if !csrfOK {
		// Recoverable (e.g. stale form across a server restart): render a
		// fresh login page instead of a dead-end 403.
		fresh := s.ensureAnonSession(w, r)
		s.renderLogin(w, fresh, loginPageData{
			Error:    "Your session has expired. Please try again.",
			Login:    r.Form.Get("login"),
			Redirect: r.Form.Get("redirect"),
		})
		return
	}
	if !hasSess {
		sess = s.ensureAnonSession(w, r)
	}
	login := r.Form.Get("login")
	password := r.Form.Get("password")
	redirect := r.Form.Get("redirect")

	env := s.NewEnvironment()
	uid, user, authed := AuthenticateUser(env, login, password)
	if !authed {
		s.Sessions.SetAuthLogin(sess.ID, login)
		s.renderLogin(w, sess, loginPageData{
			Error: "Wrong login/password", Login: login, Redirect: redirect,
		})
		return
	}
	// Rotate the sid on privilege change.
	s.Sessions.Destroy(sess.ID)
	fresh := s.Sessions.AuthenticateBind(uid, login, s.Cfg.DBName, Fingerprint(user))
	s.setSessionCookie(w, fresh)
	http.Redirect(w, r, sanitizeRedirect(redirect), http.StatusSeeOther)
}

func (s *Server) handleWebClient(w http.ResponseWriter, r *http.Request) {
	sess, user, uid, authed := s.authedSession(r)
	if !authed {
		http.Redirect(w, r, "/web/login?redirect=%2Fweb", http.StatusSeeOther)
		return
	}
	s.Sessions.Touch(sess.ID)
	infoJSON, _ := json.Marshal(s.sessionInfo(s.NewEnvironment(), user, uid))
	// Escape < > & for safe embedding in a script block.
	infoStr := strings.NewReplacer("<", "\\u003c", ">", "\\u003e", "&", "\\u0026").Replace(string(infoJSON))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	_, _ = w.Write([]byte(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1, user-scalable=no"/>
<meta name="theme-color" content="#71639e"/>
<title>Godoo</title>
<link rel="manifest" href="/web/manifest.webmanifest" crossorigin="use-credentials"/>
<script type="text/javascript">
{
    window.odoo = window.odoo || {};
    odoo.csrf_token = "` + sess.CSRF + `";
    odoo.debug = "";
    odoo.__session_info__ = ` + infoStr + `;
    odoo.reloadMenus = () => fetch("/web/webclient/load_menus", {cache: "no-store"}).then(res => res.json());
    odoo.loadMenusPromise = odoo.reloadMenus();
}
</script>
<link rel="stylesheet" href="/web/assets/web.assets_web.css"/>
<link rel="stylesheet" href="/web/assets/web.assets_web_print.css" media="print"/>
<script src="/web/assets/web.assets_web.js"></script>
</head>
<body class="o_web_client">
</body>
</html>`))
}

type authenticateParams struct {
	DB       string `json:"db"`
	Login    string `json:"login"`
	Password string `json:"password"`
}

func (s *Server) handleAuthenticate(w http.ResponseWriter, r *http.Request) {
	req, ok := parseRPC(r)
	if !ok {
		writeRPCError(w, nil, "builtins.ValueError", "invalid JSON-RPC request")
		return
	}
	var params authenticateParams
	_ = json.Unmarshal(req.Params, &params)
	if params.DB != s.Cfg.DBName {
		writeRPCError(w, req.ID, "odoo.exceptions.AccessError", "Database not found.")
		return
	}
	env := s.NewEnvironment()
	uid, user, authed := AuthenticateUser(env, params.Login, params.Password)
	if !authed {
		writeRPCError(w, req.ID, "odoo.exceptions.AccessDenied", "Access Denied")
		return
	}
	if old, ok := s.sessionFromRequest(r); ok {
		s.Sessions.Destroy(old.ID)
	}
	sess := s.Sessions.AuthenticateBind(uid, params.Login, s.Cfg.DBName, Fingerprint(user))
	s.setSessionCookie(w, sess)
	writeRPCResult(w, req.ID, s.sessionInfo(env, user, uid))
}

func (s *Server) handleGetSessionInfo(w http.ResponseWriter, r *http.Request) {
	req, _ := parseRPC(r)
	sess, user, uid, authed := s.authedSession(r)
	if !authed {
		writeRPCError(w, req.ID, "odoo.exceptions.AccessDenied", "Access Denied")
		return
	}
	s.Sessions.Touch(sess.ID)
	writeRPCResult(w, req.ID, s.sessionInfo(s.NewEnvironment(), user, uid))
}

func (s *Server) handleDestroy(w http.ResponseWriter, r *http.Request) {
	req, _ := parseRPC(r)
	if sess, ok := s.sessionFromRequest(r); ok {
		s.Sessions.Destroy(sess.ID)
	}
	s.clearSessionCookie(w)
	writeRPCResult(w, req.ID, nil)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if sess, ok := s.sessionFromRequest(r); ok {
		s.Sessions.Destroy(sess.ID)
	}
	s.clearSessionCookie(w)
	target := r.URL.Query().Get("redirect")
	if target == "" {
		target = "/web/login"
	}
	http.Redirect(w, r, sanitizeRedirect(target), http.StatusSeeOther)
}

// sessionInfo builds the Odoo 19 session_info payload (key set verified
// against the Python reference). Values that need later-phase data
// (currencies, settings, translations) are empty for now.
func (s *Server) sessionInfo(env *orm.Env, user orm.Attrs, uid int) map[string]any {
	login, _ := user["login"].(string)
	name, _ := user["name"].(string)
	if name == "" {
		name = login
	}
	lang, _ := user["lang"].(string)
	if lang == "" {
		lang = "en_US"
	}
	companyID, _ := orm.ToInt(user["company_id"])
	companyName := ""
	allowed := map[string]any{}
	if companyID != 0 {
		if company, ok := env.Store.Get("res.company", companyID); ok {
			companyName, _ = company["name"].(string)
		}
		allowed[strconv.Itoa(companyID)] = map[string]any{
			"id": companyID, "name": companyName, "sequence": 0,
			"child_ids": []any{}, "parent_id": false, "currency_id": nil,
		}
	}
	hashInput := strings.Join(s.Registry.Loaded, ",") + "|" + s.Cfg.DBName
	sum := sha256.Sum256([]byte(hashInput))

	return map[string]any{
		"uid": uid, "is_system": false, "is_admin": login == "admin",
		"is_public": false, "is_internal_user": true,
		"user_context": map[string]any{
			"lang": lang, "tz": "UTC", "uid": uid,
			"allowed_company_ids": []any{companyID},
		},
		"db":                   s.Cfg.DBName,
		"registry_hash":        hex.EncodeToString(sum[:]),
		"user_settings":        map[string]any{},
		"server_version":       "19.0",
		"server_version_info":  []any{19, 0, 0, "final", 0, ""},
		"support_url":          "https://github.com/lucyjones2059/Godoo",
		"name":                 name,
		"username":             login,
		"quick_login":          true,
		"partner_write_date":   nil,
		"partner_display_name": name,
		"partner_id":           nil,
		"web.base.url":         "",
		"active_ids_limit":     20000,
		"numbering_system":     false,
		"profile_session":      nil,
		"profile_collectors":   nil,
		"profile_params":       map[string]any{},
		"bundle_params":        map[string]any{},
		"currencies":           []any{},
		"groups":               map[string]any{},
		"home_action_id":       false,
		"max_file_upload_size": 268435456,
		"show_effect":          true,
		"test_mode":            false,
		"translation_hash":     s.translationHash(lang),
		"view_info": map[string]any{
			"list":     map[string]any{"display_name": "List", "icon": "oi oi-view-list", "multi_record": true},
			"form":     map[string]any{"display_name": "Form", "icon": "fa fa-address-card", "multi_record": false},
			"graph":    map[string]any{"display_name": "Graph", "icon": "fa fa-area-chart", "multi_record": true},
			"pivot":    map[string]any{"display_name": "Pivot", "icon": "oi oi-view-pivot", "multi_record": true},
			"kanban":   map[string]any{"display_name": "Kanban", "icon": "oi oi-view-kanban", "multi_record": true},
			"calendar": map[string]any{"display_name": "Calendar", "icon": "fa fa-calendar", "multi_record": true},
			"search":   map[string]any{"display_name": "Search", "icon": "oi oi-search", "multi_record": true},
		},
		"user_companies": map[string]any{
			"current_company":               companyID,
			"allowed_companies":             allowed,
			"disallowed_ancestor_companies": map[string]any{},
		},
	}
}
