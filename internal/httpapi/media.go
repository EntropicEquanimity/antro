package httpapi

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// mountMedia lets the dashboard hand antro a file the person dropped on the
// page. Browsers never reveal a dropped file's path, so the bytes are copied
// into the media folder and the copy's path is used from then on.
func (d Deps) mountMedia(mux *http.ServeMux) {
	if d.MediaDir == "" {
		return
	}
	mux.HandleFunc("POST /api/v1/media", d.receiveMedia)
}

// receiveMedia stores the request body as media/incoming/<time>-<name>.
// The name comes from ?name=; the body is the raw file.
func (d Deps) receiveMedia(w http.ResponseWriter, r *http.Request) {
	name := safeName(r.URL.Query().Get("name"))
	if name == "" {
		WriteError(w, http.StatusBadRequest, "invalid", "add ?name= with the file's name")
		return
	}
	dir := filepath.Join(d.MediaDir, "incoming")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		WriteError(w, http.StatusInternalServerError, "storage", err.Error())
		return
	}
	path := filepath.Join(dir, d.Clock.Now().Format("20060102-150405")+"-"+name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		path = filepath.Join(dir, d.Clock.Now().Format("20060102-150405")+"-"+itoa(int(time.Now().UnixNano()%100000))+"-"+name)
		f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "storage", err.Error())
		return
	}
	n, err := io.Copy(f, r.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || n == 0 {
		os.Remove(path)
		msg := "the file was empty"
		if err != nil {
			msg = "copying the file failed: " + err.Error()
		}
		WriteError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	d.Log.Info("media received", "file", filepath.Base(path), "bytes", n)
	WriteJSON(w, http.StatusCreated, map[string]any{"path": path, "name": name, "bytes": n})
}

// safeName keeps a file name usable on Windows: no folders, no reserved
// characters, at most 120 characters.
func safeName(s string) string {
	// path.Base, not filepath.Base: on Windows filepath.Base reads "a:" as a
	// drive and drops it, so "a:b.png" would lose its "a".
	s = path.Base(strings.ReplaceAll(s, `\`, "/"))
	if s == "." || s == "/" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case strings.ContainsRune(`<>:"/\|?*`, r), unicode.IsControl(r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), " .")
	if rs := []rune(out); len(rs) > 120 {
		ext := filepath.Ext(out)
		out = string(rs[:120-len([]rune(ext))]) + ext
	}
	return out
}
