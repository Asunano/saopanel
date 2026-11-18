// Package webui serves the embedded SPA: pre-compressed assets, immutable
// caching for hashed filenames, and an index.html fallback for client-side
// routes.
//
// Compression happens once at startup. The bundle is ~300KB raw, so gzipping
// it costs a few milliseconds and saves the server from compressing the same
// bytes for every request on a 1C box.
package webui

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"

	"saopanel/web"
)

// Assets is the immutable, in-memory view of dist/.
type Assets struct {
	files map[string]asset
	index asset
}

type asset struct {
	body      []byte
	gz        []byte
	ctype     string
	immutable bool
}

// New loads dist/ from the binary and prepares the gzip variants.
func New() (*Assets, error) {
	a := &Assets{files: make(map[string]asset, 16)}

	err := fs.WalkDir(web.Dist, "dist", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		raw, err := web.Dist.ReadFile(p)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(p, "dist/")
		entry := asset{
			body:      raw,
			ctype:     contentType(name),
			immutable: strings.HasPrefix(name, "assets/"),
		}
		if compressible(name) {
			entry.gz = gzipBytes(raw)
		}
		a.files[name] = entry
		return nil
	})
	if err != nil {
		return nil, err
	}

	idx, ok := a.files["index.html"]
	if !ok {
		return nil, errors.New("webui: dist/index.html is missing; run `make web` before building")
	}
	a.index = idx
	return a, nil
}

// Handler serves files and falls back to index.html for client-side routes
// (so a refresh on /site works), while a missing asset stays a 404 instead of
// returning HTML to a <script> tag.
func (a *Assets) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" || name == "." {
			name = "index.html"
		}

		f, ok := a.files[name]
		if !ok {
			// A path with an extension is an asset request; anything else is a
			// client-side route.
			if strings.Contains(path.Base(name), ".") {
				http.NotFound(w, r)
				return
			}
			f = a.index
		}

		h := w.Header()
		h.Set("Content-Type", f.ctype)
		h.Add("Vary", "Accept-Encoding")
		if f.immutable {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			// index.html must revalidate so a new deployment is picked up.
			h.Set("Cache-Control", "no-cache")
		}

		body := f.body
		if f.gz != nil && acceptsGzip(r.Header.Get("Accept-Encoding")) {
			h.Set("Content-Encoding", "gzip")
			body = f.gz
		}
		h.Set("Content-Length", strconv.Itoa(len(body)))

		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(body)
	})
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		enc := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if strings.EqualFold(enc, "gzip") {
			return true
		}
	}
	return false
}

func compressible(name string) bool {
	switch path.Ext(name) {
	case ".html", ".js", ".css", ".svg", ".json", ".txt", ".map", ".webmanifest":
		return true
	}
	return false
}

func contentType(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map", ".webmanifest":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}

func gzipBytes(raw []byte) []byte {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil
	}
	if _, err := zw.Write(raw); err != nil {
		return nil
	}
	if err := zw.Close(); err != nil {
		return nil
	}
	return buf.Bytes()
}
