package web

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type item struct {
	Name    string
	RelPath string
}

func listImages(root string) []item {
	var it []item
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		switch ext {
		case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		default:
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		it = append(it, item{Name: d.Name(), RelPath: rel})
		return nil
	})
	sort.Slice(it, func(i, j int) bool { return strings.ToLower(it[i].Name) < strings.ToLower(it[j].Name) })
	return it
}

func firstSegment(s string) string {
	if i := strings.IndexByte(s, '/'); i >= 0 {
		return s[:i]
	}
	return s
}

func safeJoin(root, rel string) (string, bool) {
	rel = strings.TrimPrefix(rel, "/")
	clean := filepath.Clean(rel)
	full := filepath.Join(root, clean)
	if !strings.HasPrefix(full, root) {
		return "", false
	}
	return full, true
}

func serveFile(w http.ResponseWriter, r *http.Request, path, ct string) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if ct == "" {
		ct = mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
		if ct == "" {
			ct = "application/octet-stream"
		}
	}
	w.Header().Set("Content-Type", ct)
	http.ServeContent(w, r, filepath.Base(path), time.Now(), f)
}
