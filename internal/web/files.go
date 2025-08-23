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
)

type Item struct {
	Name    string
	RelPath string
	Size    int64
	Mod     time.Time
}

var imgExt = map[string]struct{}{
	".jpg": {}, ".jpeg": {}, ".png": {}, ".gif": {}, ".webp": {}, ".tif": {}, ".tiff": {},
}

// Nur flaches Verzeichnis scannen. Kein Decoding, kein Hashing.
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
		rel, err := filepath.Rel(root, p) // WICHTIG: immer relativ machen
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
	// optional sortieren
	sort.Slice(out, func(i, j int) bool { return out[i].RelPath < out[j].RelPath })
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
