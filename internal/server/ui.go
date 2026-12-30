package server

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// web/ is built into dist. Only the placeholder is committed: it is served when nothing was built.
//
//go:embed all:dist
var embedded embed.FS

// The types are written here because Go reads them from the registry on Windows, where another program may have changed
// them: a browser refuses a script that is not announced as one.
var types = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
}

// serveUI serves the interface. The routes of the page are not files: they get index.html.
func (s *Server) serveUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	hashed := strings.HasPrefix(name, "assets/") // Vite puts a digest in these names: their content never changes
	info, err := fs.Stat(s.ui, name)
	switch {
	case err == nil && !info.IsDir():
	case hashed:
		http.NotFound(w, r) // a page of an older build: index.html would be read as a script
		return
	default:
		name = "index.html"
		if _, err := fs.Stat(s.ui, name); err != nil {
			name = "placeholder.html"
		}
	}
	content, err := fs.ReadFile(s.ui, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if name == "index.html" { // a browser that reads one language and shows another offers to translate
		content = bytes.Replace(content, []byte(`<html lang="en"`), []byte(`<html lang="`+s.lang(r)+`"`), 1)
		w.Header().Set("Vary", "Accept-Language")
	}
	cache := "no-cache"
	if hashed {
		cache = "public, max-age=31536000, immutable"
	}
	w.Header().Set("Cache-Control", cache)
	kind := types[path.Ext(name)]
	if kind == "" {
		kind = "application/octet-stream"
	}
	w.Header().Set("Content-Type", kind)
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute))
	w.Write(content)
}

// lang is the language that the page will choose, as pickLang does in web/src/i18n.ts: the one of the settings, or the first
// one of the browser that exists.
func (s *Server) lang(r *http.Request) string {
	if set, err := s.core.Settings(r.Context()); err == nil && set.Lang != "" {
		return set.Lang
	}
	for _, tag := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(tag)), ";")
		if main, _, _ := strings.Cut(tag, "-"); main == "fr" || main == "en" {
			return main
		}
	}
	return "en"
}
