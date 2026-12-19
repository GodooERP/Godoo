package webroutes

import (
	"log/slog"
	"net/http"
	"strings"
)

// handleAssetBundle serves generated bundles at /web/assets/<bundle>.js|css,
// mirroring Odoo's asset URLs (t-call-assets output).
func (s *Server) handleAssetBundle(w http.ResponseWriter, r *http.Request) {
	if s.Assets == nil {
		http.NotFound(w, r)
		return
	}
	file := r.PathValue("file")
	var content []byte
	var contentType string
	var err error
	switch {
	case strings.HasSuffix(file, ".js"):
		content, err = s.Assets.BundleJS(strings.TrimSuffix(file, ".js"))
		contentType = "application/javascript; charset=utf-8"
	case strings.HasSuffix(file, ".css"):
		content, err = s.Assets.BundleCSS(strings.TrimSuffix(file, ".css"))
		contentType = "text/css; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Warn("asset bundle generation failed", "file", file, "err", err)
		http.Error(w, "asset bundle unavailable: "+file, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(content)
}
