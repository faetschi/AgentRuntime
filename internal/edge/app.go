package edge

import (
	"bytes"
	"compress/gzip"
	"embed"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// The admin pages that run in the browser: static files that web/admin builds into app/dist. Go builds without them
// too, and then the server draws those pages itself.

//go:embed all:app
var appFiles embed.FS

// appPath is where the files are. They hold no secrets, so like the style sheet they need no login.
const appPath = "/_agentruntime/app/"

type appFile struct {
	kind        string
	plain, gzip []byte
}

// loadApp reads the built files, compressed once. It returns nil if there are none.
func loadApp(from fs.FS) (map[string]appFile, error) {
	dist, err := fs.Sub(from, "app/dist")
	if err != nil {
		return nil, err
	}
	if _, err := fs.Stat(dist, "index.html"); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	files := map[string]appFile{}
	return files, fs.WalkDir(dist, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		plain, err := fs.ReadFile(dist, name)
		if err != nil {
			return err
		}
		var b bytes.Buffer
		z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
		_, err = z.Write(plain)
		err = errors.Join(err, z.Close())
		files[name] = appFile{mime.TypeByExtension(path.Ext(name)), plain, b.Bytes()}
		return err
	})
}

func (f appFile) serve(w http.ResponseWriter, r *http.Request) {
	h, body := w.Header(), f.plain
	h.Set("Content-Type", f.kind)
	h.Set("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		body = f.gzip
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
}

func (e *edge) serveApp(w http.ResponseWriter, r *http.Request) {
	f, ok := e.app[strings.TrimPrefix(r.URL.Path, appPath)]
	if !ok {
		notFound(w, r)
		return
	}
	// A file's name changes with what is in it.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	f.serve(w, r)
}

// startApp answers with the page that loads the script. Only this page may run it, and it may only ask this server.
func (a *admin) startApp() {
	a.w.Header().Set("Content-Security-Policy", a.csp("'self'")+"; connect-src 'self'")
	a.app["index.html"].serve(a.w, a.r)
}
