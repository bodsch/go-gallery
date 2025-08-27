package web

import (
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"example.com/gallery/internal/config"
	"example.com/gallery/internal/thumbs"
)

/* --- minimaler albumStore für Tests --- */

type memStore struct{ list []config.Album }

func (m memStore) Visible(user string, groups []string) []config.Album {
	out := make([]config.Album, 0, len(m.list))
	for _, a := range m.list {
		if canSee(user, groups, a) {
			out = append(out, a)
		}
	}
	return out
}
func (m memStore) Get(key string) (config.Album, bool) {
	for _, a := range m.list {
		if a.Key == key {
			return a, true
		}
	}
	return config.Album{}, false
}
func (m memStore) All() []config.Album { return m.list }

/* --- Test-Hilfen --- */

func e2eNewHandler(t *testing.T, root, cache string) http.Handler {
	t.Helper()

	cfg := config.Config{
		Server: config.Server{
			Addr:       ":0",
			Root:       root,
			Title:      "t",
			Secret:     "change-me-32bytes-min",
			CookieName: "gal_sess",
			PerPage:    24,
		},
		Albums: []config.Album{
			{Key: "OctoOps", Name: "OctoOps", Dir: "octoops", Public: true},
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg validate: %v", err)
	}

	th := thumbs.New(cfg.Server.Root, cache, 512, 512)
	th.EnableJanitor(0, 0, 24*time.Hour)

	store := memStore{list: cfg.Albums}
	h := NewServer(cfg, NoAuth{}, store, th)
	return h
}

func writeJPEG(t *testing.T, path string, w, h int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{200, 200, 200, 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create img: %v", err)
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 82}); err != nil {
		_ = f.Close()
		t.Fatalf("encode: %v", err)
	}
	_ = f.Close()
}

/* --- E2E-Tests --- */

func TestE2E_Files_KeyMapping_OK(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	writeJPEG(t, filepath.Join(root, "octoops", "a.jpg"), 640, 480)

	ts := httptest.NewServer(e2eNewHandler(t, root, cache))
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/files/OctoOps/a.jpg")
	if err != nil {
		t.Fatalf("GET /files: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" || ct[:10] != "image/jpeg"[:10] {
		t.Fatalf("content-type = %q, want image/jpeg", ct)
	}
}

func TestE2E_Thumbs_KeyMapping_OnDemand_OK(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	writeJPEG(t, filepath.Join(root, "octoops", "b.jpg"), 800, 600)

	ts := httptest.NewServer(e2eNewHandler(t, root, cache))
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/thumbs/OctoOps/b.jpg")
	if err != nil {
		t.Fatalf("GET /thumbs: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" || ct[:10] != "image/jpeg"[:10] {
		t.Fatalf("content-type = %q, want image/jpeg", ct)
	}
	entries, err := os.ReadDir(cache)
	if err != nil {
		t.Fatalf("readdir cache: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("no cache artifacts written")
	}
}

func TestE2E_UnknownKey_404(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	writeJPEG(t, filepath.Join(root, "octoops", "c.jpg"), 320, 240)

	ts := httptest.NewServer(e2eNewHandler(t, root, cache))
	defer ts.Close()

	for _, p := range []string{
		"/files/Unknown/c.jpg",
		"/thumbs/Unknown/c.jpg",
	} {
		resp, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", p, resp.StatusCode)
		}
	}
}
