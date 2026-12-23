// Package webroutes serves the Odoo web-client entry points: login page,
// cookie sessions, and /web/session/* JSON-RPC, mirroring
// odoo/addons/web/controllers/{home,session}.py.
package webroutes

import (
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strings"

	"godoo/internal/addons/base"
	"godoo/internal/addons/web"
	"godoo/internal/assets"
	"godoo/internal/auth"
	"godoo/internal/config"
	"godoo/internal/orm"
	"godoo/internal/session"
)

//go:embed templates/login.html
var loginTemplate string

// Server holds the dependencies of the web handlers.
type Server struct {
	Cfg            *config.Config
	Registry       *orm.Registry
	Sessions       session.Store
	NewEnvironment func() *orm.Env
	// BeginTx, when set, runs each mutating RPC in one transaction
	// (commit on success, rollback on error). Nil = autocommit env.
	BeginTx func() (*orm.Env, func() error, func() error, error)
	// Assets, when set, enables /web/assets/<bundle>.js|css generation.
	Assets *assets.Provider

	loginTmpl    *template.Template
	staticFS     fs.FS
	baseStaticFS fs.FS
}

// New builds a Server. staticFS is rooted at the web static directory.
func New(cfg *config.Config, reg *orm.Registry, sessions session.Store, newEnv func() *orm.Env) (*Server, error) {
	tmpl, err := template.New("login").Parse(loginTemplate)
	if err != nil {
		return nil, err
	}
	staticFS, err := fs.Sub(web.Static, "static")
	if err != nil {
		return nil, err
	}
	baseStaticFS, err := fs.Sub(base.Static, "static")
	if err != nil {
		return nil, err
	}
	return &Server{Cfg: cfg, Registry: reg, Sessions: sessions, NewEnvironment: newEnv,
		loginTmpl: tmpl, staticFS: staticFS, baseStaticFS: baseStaticFS}, nil
}

// Register mounts all web routes on mux.
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /web/login", s.handleLoginPage)
	mux.HandleFunc("POST /web/login", s.handleLoginPost)
	mux.HandleFunc("GET /web", s.handleWebClient)
	mux.HandleFunc("GET /odoo", s.handleWebClient)
	mux.HandleFunc("GET /odoo/{rest...}", s.handleWebClient)
	mux.HandleFunc("GET /scoped_app/{rest...}", s.handleWebClient)
	mux.HandleFunc("POST /web/session/authenticate", s.handleAuthenticate)
	mux.HandleFunc("POST /web/session/get_session_info", s.handleGetSessionInfo)
	mux.HandleFunc("POST /web/session/destroy", s.handleDestroy)
	mux.HandleFunc("GET /web/session/logout", s.handleLogout)
	mux.HandleFunc("POST /web/dataset/call_kw", s.handleCallKW)
	mux.HandleFunc("POST /web/dataset/call_kw/{rest...}", s.handleCallKW)
	// Form object buttons (type="object") post to call_button, not
	// call_kw (Python DataSet.call_button: call_kw dispatch + clean_action
	// on dict results). Same handler: OWL sends model/method both in the
	// path and the params body.
	mux.HandleFunc("POST /web/dataset/call_button", s.handleCallKW)
	mux.HandleFunc("POST /web/dataset/call_button/{rest...}", s.handleCallKW)
	mux.HandleFunc("GET /web/webclient/load_menus", s.handleLoadMenus)
	mux.HandleFunc("GET /web/webclient/translations", s.handleTranslations)
	mux.HandleFunc("GET /web/manifest.webmanifest", s.handleWebManifest)
	mux.HandleFunc("GET /web/assets/{file}", s.handleAssetBundle)
	mux.HandleFunc("GET /web/bundle/{bundle}", s.handleBundle)
	mux.HandleFunc("POST /web/action/load", s.handleActionLoad)
	mux.HandleFunc("POST /web/action/load_breadcrumbs", s.handleLoadBreadcrumbs)
	mux.HandleFunc("POST /web/webclient/version_info", s.handleVersionInfo)
	mux.HandleFunc("GET /web/service-worker.js", s.handleServiceWorker)
	mux.HandleFunc("GET /web/image", s.handleImage)
	mux.HandleFunc("GET /web/image/{rest...}", s.handleImage)
	mux.HandleFunc("GET /web/binary/company_logo", s.handleCompanyLogo)
	mux.Handle("GET /base/static/", http.StripPrefix("/base/static/", http.FileServerFS(s.baseStaticFS)))
	mux.Handle("GET /web/static/", http.StripPrefix("/web/static/", http.FileServerFS(s.staticFS)))
}

// SeedAdmin creates the initial company and admin user the first time the
// database is initialized (mirrors Odoo base data: login "admin" with the
// fixed default password "admin", external IDs base.main_company and
// base.user_admin). Idempotent: never resets an existing admin's password,
// and backfills the base external IDs on databases seeded before
// ir.model.data existed.
func SeedAdmin(env *orm.Env) error {
	if ids := env.Store.Search("res.users", "login", "admin"); len(ids) > 0 {
		userID := ids[0]
		if err := env.SetXMLID("base", "user_admin", "res.users", userID, true); err != nil {
			return fmt.Errorf("seed admin xmlid: %w", err)
		}
		if user, ok := env.Store.Get("res.users", userID); ok {
			if companyID, _ := orm.ToInt(user["company_id"]); companyID != 0 {
				if err := env.SetXMLID("base", "main_company", "res.company", companyID, true); err != nil {
					return fmt.Errorf("seed company xmlid: %w", err)
				}
			}
		}
		return nil
	}
	companyID, err := env.Create("res.company", orm.Attrs{"name": "My Company"})
	if err != nil {
		return fmt.Errorf("seed company: %w", err)
	}
	if err := env.SetXMLID("base", "main_company", "res.company", companyID, true); err != nil {
		return fmt.Errorf("seed company xmlid: %w", err)
	}
	hash, err := auth.HashPassword("admin")
	if err != nil {
		return fmt.Errorf("hash admin password: %w", err)
	}
	userID, err := env.Create("res.users", orm.Attrs{
		"login": "admin", "password": hash, "name": "Administrator",
		"company_id": companyID,
	})
	if err != nil {
		return fmt.Errorf("seed admin user: %w", err)
	}
	if err := env.SetXMLID("base", "user_admin", "res.users", userID, true); err != nil {
		return fmt.Errorf("seed admin xmlid: %w", err)
	}
	return nil
}

// AuthenticateUser checks login/password against res.users records.
// Returns the user id and record copy on success.
func AuthenticateUser(env *orm.Env, login, password string) (int, orm.Attrs, bool) {
	ids := env.Store.Search("res.users", "login", login)
	if len(ids) == 0 {
		return 0, nil, false
	}
	user, ok := env.Store.Get("res.users", ids[0])
	if !ok {
		return 0, nil, false
	}
	if active, isBool := user["active"].(bool); isBool && !active {
		return 0, nil, false
	}
	stored, _ := user["password"].(string)
	if !auth.VerifyPassword(password, stored) {
		return 0, nil, false
	}
	return ids[0], user, true
}

// Fingerprint binds a session to the user's current password hash, so a
// password change invalidates existing sessions (Odoo session tokens).
func Fingerprint(user orm.Attrs) string {
	stored, _ := user["password"].(string)
	sum := sha256.Sum256([]byte(stored))
	return hex.EncodeToString(sum[:])
}

func (s *Server) sessionFromRequest(r *http.Request) (*session.Session, bool) {
	cookie, err := r.Cookie("session_id")
	if err != nil {
		return nil, false
	}
	return s.Sessions.Get(cookie.Value)
}

// authedSession resolves the request's session to a logged-in user,
// revalidating the password fingerprint.
func (s *Server) authedSession(r *http.Request) (*session.Session, orm.Attrs, int, bool) {
	sess, ok := s.sessionFromRequest(r)
	if !ok || sess.UID == 0 {
		return nil, nil, 0, false
	}
	env := s.NewEnvironment()
	user, exists := env.Store.Get("res.users", sess.UID)
	if !exists {
		s.Sessions.Destroy(sess.ID)
		return nil, nil, 0, false
	}
	if !strings.EqualFold(sess.Fingerprint, Fingerprint(user)) ||
		subtle.ConstantTimeCompare([]byte(sess.Fingerprint), []byte(Fingerprint(user))) != 1 {
		s.Sessions.Destroy(sess.ID)
		return nil, nil, 0, false
	}
	return sess, user, sess.UID, true
}

func (s *Server) setSessionCookie(w http.ResponseWriter, sess *session.Session) {
	http.SetCookie(w, &http.Cookie{
		Name: "session_id", Value: sess.ID, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: int(session.DefaultTTL.Seconds()),
	})
	// Double-submit CSRF cookie: lets a rendered login form survive a
	// server restart (in-memory sessions are lost, cookies are not).
	http.SetCookie(w, &http.Cookie{
		Name: "csrf_token", Value: sess.CSRF, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: int(session.DefaultTTL.Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: "session_id", Value: "", Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
	http.SetCookie(w, &http.Cookie{
		Name: "csrf_token", Value: "", Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
}

// sanitizeRedirect accepts only same-site absolute paths (no open redirect).
func sanitizeRedirect(s string) string {
	if s == "" || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") ||
		strings.Contains(s, "\\") {
		return "/web"
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "/web"
		}
	}
	return s
}
