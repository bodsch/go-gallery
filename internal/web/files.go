package web

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Item struct {
	Name    string
	RelPath string
}

var imgExt = map[string]struct{}{
	".jpg": {}, ".jpeg": {}, ".png": {}, ".gif": {}, ".webp": {}, ".tif": {}, ".tiff": {},
}

// Nur flaches Verzeichnis scannen. Kein Decoding, kein Hashing.
func listImages(root string) []Item {
	entries, _ := os.ReadDir(root)
	out := make([]Item, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if _, ok := imgExt[ext]; !ok {
			continue
		}
		out = append(out, Item{
			Name:    name,
			RelPath: filepath.ToSlash(name),
		})
	}
	return out
}

// Path-Traversal verhindern und nur reguläre Dateien zulassen.
func safeJoin(root, rel string) (string, bool) {
	rel = filepath.FromSlash(rel)
	if strings.Contains(rel, "..") {
		return "", false
	}
	full := filepath.Join(root, rel)
	if !strings.HasPrefix(full, root) {
		return "", false
	}
	fi, err := os.Stat(full)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	return full, true
}

// Erstes Segment eines Pfads extrahieren (bis zum nächsten '/').
func firstSegment(p string) string {
	if i := strings.IndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return p
}

// Datei effizient senden. Content-Type optional vorgeben.
func serveFile(w http.ResponseWriter, r *http.Request, path string, ct string) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	if ct == "" {
		ct = mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	}
	if ct != "" {
		w.Header().Set("Content-Type", ct)
	}

	fi, err := f.Stat()
	var mod time.Time
	if err == nil {
		mod = fi.ModTime()
	}
	http.ServeContent(w, r, filepath.Base(path), mod, f)
}
