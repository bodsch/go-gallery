package web

import (
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bodsch.me/gallery/internal/config"
	"bodsch.me/gallery/internal/thumbs"
)

// noRedirectClient liefert einen HTTP-Client, der Redirects NICHT folgt,
// damit Tests den tatsächlichen Statuscode/Location prüfen können.
func noRedirectClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

/* --- minimaler albumStore für Tests --- */

type memStore struct{ list []config.Album }

func (m memStore) Visible(user string, groups []string) []config.Album {
	out := make([]config.Album, 0, len(m.list))
	for _, a := range m.list {
		if canList(user, groups, a) {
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

func e2eNewHandler(t *testing.T, root, cache string, albums []config.Album) http.Handler {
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
		Albums: albums,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg validate: %v", err)
	}

	th := thumbs.New(cfg.Server.Root, cache, 512, 512)
	// Janitor neutralisieren
	th.EnableJanitor(0, 0, 24*time.Hour)

	store := memStore{list: cfg.Albums}
	return NewServer(cfg, NoAuth{}, store, th)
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

	albs := []config.Album{{Key: "OctoOps", Name: "OctoOps", Dir: "octoops", Public: true}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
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

	albs := []config.Album{{Key: "OctoOps", Name: "OctoOps", Dir: "octoops", Public: true}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/thumbs/OctoOps/b.jpg")
	if err != nil {
		t.Fatalf("GET /thumbs: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	ents, err := os.ReadDir(cache)
	if err != nil {
		t.Fatalf("readdir cache: %v", err)
	}
	if len(ents) == 0 {
		t.Fatalf("no cache artifacts written")
	}
}

func TestE2E_UnknownKey_404(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	writeJPEG(t, filepath.Join(root, "octoops", "c.jpg"), 320, 240)

	albs := []config.Album{{Key: "OctoOps", Name: "OctoOps", Dir: "octoops", Public: true}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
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

func TestE2E_PathTraversal_404(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	writeJPEG(t, filepath.Join(root, "octoops", "a.jpg"), 32, 32)
	albs := []config.Album{{Key: "OctoOps", Name: "OctoOps", Dir: "octoops", Public: true}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	// Hinweis: Go normalisiert "../" client- und mux-seitig, sodass der Pfad
	// den Handler gar nicht mit "../" erreicht. Entscheidend ist daher: es
	// darf KEIN Inhalt außerhalb von root (z.B. /etc/passwd) ausgeliefert
	// werden. safeJoin selbst wird zusätzlich im Unit-Test abgedeckt.
	resp, err := noRedirectClient().Get(ts.URL + "/files/OctoOps/../../etc/passwd")
	if err != nil {
		t.Fatalf("GET traversal: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "root:") || strings.Contains(string(body), ":/bin/") {
		t.Fatalf("path traversal leaked file outside root (status=%d)", resp.StatusCode)
	}
}

func TestE2E_PrivateAlbum_Anon_Redirect_Then_OK(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "privdir"), 0o755)

	albs := []config.Album{{
		Key: "priv", Name: "priv", Dir: "privdir",
		Public: false, RequireLogin: true,
	}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	// anonym -> redirect auf login (Client darf dem Redirect NICHT folgen,
	// sonst sieht der Test die 200 der Login-Seite statt des 3xx).
	resp, err := noRedirectClient().Get(ts.URL + "/album/priv")
	if err != nil {
		t.Fatalf("GET /album/priv: %v", err)
	}
	loc := resp.Header.Get("Location")
	resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode > 399 || loc == "" {
		t.Fatalf("want redirect to login, got status=%d location=%q", resp.StatusCode, loc)
	}
	if !strings.Contains(loc, "/login") {
		t.Fatalf("redirect should point to /login, got %q", loc)
	}

	// eingeloggt -> 200
	req := httptest.NewRequest("GET", "/album/priv", nil)
	setTestSession(Instance().sess, req, "alice", nil)
	rr := httptest.NewRecorder()
	Instance().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("logged-in should see album: %d", rr.Code)
	}
}

func TestE2E_AllowUsers_Priority_OverGroups(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "gated"), 0o755)

	albs := []config.Album{{
		Key: "gate", Name: "gate", Dir: "gated",
		Public: false, RequireLogin: true,
		RequireGroups: []string{"admins"},
		AllowUsers:    []string{"alice"}, // hat Vorrang
	}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	// bob ist admin, aber NICHT in allow_users -> 403
	req1 := httptest.NewRequest("GET", "/album/gate", nil)
	setTestSession(Instance().sess, req1, "bob", []string{"admins"})
	rr1 := httptest.NewRecorder()
	Instance().ServeHTTP(rr1, req1)
	if rr1.Code != http.StatusForbidden {
		t.Fatalf("bob should be 403, got %d", rr1.Code)
	}

	// alice ist in allow_users, auch ohne Gruppe -> 200
	req2 := httptest.NewRequest("GET", "/album/gate", nil)
	setTestSession(Instance().sess, req2, "alice", nil)
	rr2 := httptest.NewRecorder()
	Instance().ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("alice should be 200, got %d", rr2.Code)
	}
}

func TestE2E_LoggedIn_NotAllowed_403(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "only-alice"), 0o755)

	albs := []config.Album{{
		Key: "oa", Name: "oa", Dir: "only-alice",
		Public: false, RequireLogin: true,
		AllowUsers: []string{"alice"},
	}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	req := httptest.NewRequest("GET", "/album/oa", nil)
	setTestSession(Instance().sess, req, "bob", nil)
	rr := httptest.NewRecorder()
	Instance().ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("bob should be 403, got %d", rr.Code)
	}
}

func TestE2E_NonImage_Thumb_Build_Error_500(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	// echte Textdatei erzeugen
	path := filepath.Join(root, "octoops", "notimage.txt")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	albs := []config.Album{{Key: "OctoOps", Name: "OctoOps", Dir: "octoops", Public: true}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/thumbs/OctoOps/notimage.txt")
	if err != nil {
		t.Fatalf("GET /thumbs non-image: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}
}
