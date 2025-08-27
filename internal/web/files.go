// Datei-Utilities: Verzeichnis-Scan, sicherer Join und effiziente Auslieferung.
package web

import (
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"example.com/gallery/internal/logx"
)

// Item beschreibt eine Bilddatei im Album (relativer Pfad).
type Item struct {
	Name    string
	RelPath string
	Size    int64
	Mod     time.Time

	log *logx.Logger
}

var imgExt = map[string]struct{}{
	".jpg": {}, ".jpeg": {}, ".png": {}, ".gif": {}, ".webp": {}, ".tif": {}, ".tiff": {},
}

// listImages liefert alle Bilddateien unterhalb root als flache Liste.
// Pfade sind relativ (slash-normalisiert) und nach RelPath sortiert.
func listImages(root string) []Item {
	var out []Item
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		switch ext {
		case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".tif", ".tiff":
		default:
			return nil
		}
		fi, err := os.Stat(p)
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		out = append(out, Item{
			Name:    filepath.Base(p),
			RelPath: filepath.ToSlash(rel),
			Size:    fi.Size(),
			Mod:     fi.ModTime(),
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].RelPath < out[j].RelPath })
	return out
}

// safeJoin verhindert Path-Traversal und erlaubt nur reguläre Dateien.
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

// firstSegment liefert das erste Pfad-Segment vor dem nächsten '/'.
func firstSegment(p string) string {
	if i := strings.IndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return p
}

// serveFile liefert eine Datei mit ggf. abgeleitetem Content-Type effizient aus.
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
