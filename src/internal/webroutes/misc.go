package webroutes

import (
	"encoding/base64"
	"io/fs"
	"net/http"
)

// Small compatibility endpoints the webclient polls on startup.

// 1x1 transparent PNG, used as avatar/image placeholder.
var placeholderPNG, _ = base64.StdEncoding.DecodeString(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")

func (s *Server) handleVersionInfo(w http.ResponseWriter, r *http.Request) {
	req, _ := parseRPC(r)
	writeRPCResult(w, req.ID, map[string]any{
		"server_version":      "19.0",
		"server_version_info": []any{19, 0, 0, "final", 0, ""},
		"server_serie":        "19.0",
		"protocol_version":    1,
	})
}

func (s *Server) handleServiceWorker(w http.ResponseWriter, r *http.Request) {
	content, err := fs.ReadFile(s.staticFS, "src/service_worker.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Service-Worker-Allowed", "/")
	_, _ = w.Write(content)
}

// handleImage serves placeholder images for /web/image... routes
// (avatars etc. — real binary fields arrive with attachments work).
func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(placeholderPNG)
}

func (s *Server) handleCompanyLogo(w http.ResponseWriter, r *http.Request) {
	if content, err := fs.ReadFile(s.staticFS, "img/logo.png"); err == nil {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(content)
		return
	}
	s.handleImage(w, r)
}
