package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// dirFileHandler serves a file from the directory named by the env variable,
// chosen by ?name= (a bare filename, mapped by file when set), to callers
// allowed by allowed.
type dirFileHandler struct {
	env     string
	allowed func(*apiv1.Permissions) bool
	file    func(name string) string
}

// overlayPreviewHandler serves an overlay/watermark image: the overlay file
// is its own preview. GET /overlay-preview?name=<overlay-filename>
var overlayPreviewHandler = dirFileHandler{env: "OVERLAYS_DIR", allowed: (*apiv1.Permissions).CanExport}

// subtitleStylePreviewHandler serves the preview image paired with a subtitle
// style by basename ("Foo.ass" -> "Foo.png"), from the directory the styles
// are listed from. GET /subtitle-style-preview?name=<style-filename>
var subtitleStylePreviewHandler = dirFileHandler{
	env:     "SUBTITLE_STYLES_DIR",
	allowed: (*apiv1.Permissions).CanVBExport,
	file:    func(name string) string { return strings.TrimSuffix(name, filepath.Ext(name)) + ".png" },
}

func (h dirFileHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.allowed(PermissionsForEmail(emailFrom(r.Header))) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	dir := os.Getenv(h.env)
	if dir == "" {
		http.NotFound(w, r)
		return
	}

	name := r.URL.Query().Get("name")
	// Only a bare filename is allowed, guarding against path traversal.
	if name == "" || name != filepath.Base(name) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if h.file != nil {
		name = h.file(name)
	}

	w.Header().Set("Cache-Control", "public, max-age=300")
	http.ServeFile(w, r, filepath.Join(dir, name))
}
