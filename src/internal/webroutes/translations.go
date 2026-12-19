package webroutes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
)

// translationHash is a stable per-language hash shared by the
// translations endpoint and session_info (like Odoo's translation_hash).
func (s *Server) translationHash(lang string) string {
	sum := sha256.Sum256([]byte("translations:" + lang + ":" + strings.Join(s.Registry.Loaded, ",")))
	return hex.EncodeToString(sum[:16])
}

// langParameters returns en_US localization defaults (res.lang field
// defaults). Other languages fall back to these for now (English UI).
func langParameters() map[string]any {
	return map[string]any{
		"date_format":   "%m/%d/%Y",
		"time_format":   "%H:%M:%S",
		"week_start":    "7",
		"grouping":      "[3,0]",
		"decimal_point": ".",
		"thousands_sep": ",",
		"direction":     "ltr",
	}
}

// handleTranslations mirrors GET /web/webclient/translations
// (web/controllers/webclient.py): returns only {lang, hash} when the
// client's hash is current, otherwise the full (empty-message) payload.
func (s *Server) handleTranslations(w http.ResponseWriter, r *http.Request) {
	lang := r.URL.Query().Get("lang")
	if lang == "" {
		if _, user, _, authed := s.authedSession(r); authed {
			if l, ok := user["lang"].(string); ok && l != "" {
				lang = l
			}
		}
	}
	if lang == "" {
		lang = "en_US"
	}
	currentHash := s.translationHash(lang)
	body := map[string]any{"lang": lang, "hash": currentHash}
	if r.URL.Query().Get("hash") != currentHash {
		modules := map[string]any{}
		for _, name := range s.Registry.Loaded {
			modules[name] = map[string]any{"messages": []any{}}
		}
		body["lang_parameters"] = langParameters()
		body["modules"] = modules
		body["multi_lang"] = false
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=31536000")
	_ = json.NewEncoder(w).Encode(body)
}
