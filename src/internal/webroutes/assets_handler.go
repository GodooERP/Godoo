package webroutes

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
)

// handleBundle serves lazy-bundle descriptors at /web/bundle/<name>,
// mirroring Python's DataSet.bundle route: a JSON list of
// {"type": "script"|"link", "src": <url>} entries the client then loads.
// Unlike Python (one URL per source file) each entry points at our
// generated concatenated bundle under /web/assets/.
func (s *Server) handleBundle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	if s.Assets == nil {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("[]"))
		return
	}
	name := r.PathValue("bundle")
	hasJS, hasCSS, err := s.Assets.BundleKinds(name)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("[]"))
		return
	}
	entries := []map[string]any{}
	if hasJS {
		entries = append(entries, map[string]any{
			"type": "script", "src": "/web/assets/" + name + ".js",
		})
	}
	if hasCSS {
		entries = append(entries, map[string]any{
			"type": "link", "src": "/web/assets/" + name + ".css",
		})
	}
	_ = json.NewEncoder(w).Encode(entries)
}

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
