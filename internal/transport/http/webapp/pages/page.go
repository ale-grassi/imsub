// Package pages serves the embedded static Mini App frontend (HTML/CSS/JS),
// mirroring the embed pattern used by the OAuth landing page in the sibling
// http/pages package.
package pages

import (
	"bytes"
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed res
var resFS embed.FS

var assetsFS, _ = fs.Sub(resFS, "res")

var serveStart = time.Now()

// New builds handlers for the Mini App page and its static assets, mounted
// under basePath (e.g. "/app/creator", no trailing slash). The index route
// only serves index.html at basePath+"/" (trailing slash) so the page's
// relative asset URLs ("assets/app.js") resolve correctly; requests to
// basePath without the trailing slash are redirected there.
func New(basePath string) (index, redirectToIndex, assets http.HandlerFunc) {
	indexPath := basePath + "/"

	index = func(w http.ResponseWriter, r *http.Request) {
		serveAsset(w, r, "index.html")
	}
	redirectToIndex = func(w http.ResponseWriter, r *http.Request) {
		target := indexPath
		if r.URL != nil && r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	}
	assets = func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		if file == "" || strings.Contains(file, "..") {
			http.NotFound(w, r)
			return
		}
		serveAsset(w, r, path.Join("assets", file))
	}
	return index, redirectToIndex, assets
}

func serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	data, err := fs.ReadFile(assetsFS, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, name, serveStart, bytes.NewReader(data))
}
