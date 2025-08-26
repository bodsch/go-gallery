package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/gallery/internal/config"
	"example.com/gallery/internal/thumbs"
)

// ---- Stub Auth ----

type stubAuth struct {
	users  map[string]string
	groups map[string][]string
}

func (a *stubAuth) Authenticate(u, p string) (string, []string, error) {
	if a.users[u] == p {
		return u, a.groups[u], nil
	}
	return "", nil, nil
}

// ---- Stub AlbumStore ----

type stubAlbums struct{ all []config.Album }

func (s *stubAlbums) All() []config.Album { return append([]config.Album(nil), s.all...) }
func (s *stubAlbums) Get(key string) (config.Album, bool) {
	for _, a := range s.all {
		if a.Key == key {
			return a, true
		}
	}
	return config.Album{}, false
}

// ---- Test helpers ----

func tmpGallery(t *testing.T) (root string, cache string, cleanup func()) {
	t.Helper()
	dir := t.TempDir()
	// Alben anlegen
	for _, d := range []string{"public", "private"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Dummy-Bilder (Decoder egal, listImages prüft nur Suffix)
	for i := 0; i < 3; i++ {
		fn := filepath.Join(dir, "public", "img_"+time.Now().Format("150405")+".jpg")
		if err := os.WriteFile(fn, []byte("jpg"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		fn := filepath.Join(dir, "private", "img_"+time.Now().Format("150405")+".jpg")
		if err := os.WriteFile(fn, []byte("jpg"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cache = filepath.Join(dir, ".cache_thumbs")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, cache, func() { _ = os.RemoveAll(dir) }
}

func newHandler(t *testing.T, root, cache string, alb []config.Album, auth Authenticator) http.Handler {
	t.Helper()
	cfg := config.Config{
		Server: config.Server{
			Addr:       ":0",
			Root:       root,
			Secret:     "test-secret-32bytes-minimum",
			CookieName: "gal_sess",
			Title:      "Test",
			PerPage:    10,
			LogLevel:   "debug",
		},
	}
	th := thumbs.New(root, cache, 200, 200)
	// Janitor aus, um Flakes zu vermeiden
	h := NewServer(cfg, auth, &stubAlbums{all: alb}, th)
	return h
}

func postForm(h http.Handler, path string, vals url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(vals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func get(h http.Handler, path string, cookie string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func body(rr *httptest.ResponseRecorder) string {
	b, _ := io.ReadAll(rr.Body)
	return string(b)
}

// ---- Tests ----

func TestIndex_Anon_ShowsPublicOnly(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	alb := []config.Album{
		{Key: "public", Name: "Public", Dir: "public", Public: true},
		{Key: "priv", Name: "Private", Dir: "private", RequireLogin: true},
	}
	h := newHandler(t, root, cache, alb, &NoAuth{})

	rr := get(h, "/", "")
	if rr.Code != 200 {
		t.Fatalf("status=%d", rr.Code)
	}
	html := body(rr)
	if !strings.Contains(html, "Public") {
		t.Fatal("Public album missing")
	}
	if strings.Contains(html, "Private") {
		t.Fatal("Private album must not be visible for anon")
	}
}

func TestLogin_SetsCookie_And_AllowsPrivateAlbum(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	alb := []config.Album{
		{Key: "priv", Name: "Private", Dir: "private", RequireLogin: true},
	}
	auth := &stubAuth{users: map[string]string{"alice": "pw"}, groups: map[string][]string{}}
	h := newHandler(t, root, cache, alb, auth)

	// Login
	csrfCookie, token := getCSRF(t, h, "")
	rr := postFormWithCookie(h, "/login", url.Values{
		"username": {"alice"},
		"password": {"pw"},
		"csrf":     {token},
	}, csrfCookie)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("login status=%d", rr.Code)
	}
	cookies := rr.Header().Values("Set-Cookie")
	if len(cookies) == 0 {
		t.Fatal("missing Set-Cookie")
	}
	var sessCookie string
	for _, c := range cookies {
		if strings.HasPrefix(c, "gal_sess=") {
			sessCookie = strings.Split(c, ";")[0]
			break
		}
	}
	if sessCookie == "" {
		t.Fatal("session cookie not found")
	}

	// Index sichtbar
	rr = get(h, "/", sessCookie)
	if rr.Code != 200 {
		t.Fatalf("index with cookie status=%d", rr.Code)
	}
	if !strings.Contains(body(rr), "Private") {
		t.Fatal("Private album not visible after login")
	}

	// Zugriff aufs Album
	rr = get(h, "/album/priv", sessCookie)
	if rr.Code != 200 {
		t.Fatalf("album access status=%d", rr.Code)
	}
	if !strings.Contains(body(rr), "Private") {
		t.Fatal("album page content unexpected")
	}
}

func TestAlbum_Unauth_RedirectsToLogin(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	alb := []config.Album{
		{Key: "priv", Name: "Private", Dir: "private", RequireLogin: true},
	}
	h := newHandler(t, root, cache, alb, &NoAuth{})

	rr := get(h, "/album/priv", "")
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("status=%d", rr.Code)
	}
	loc := rr.Header().Get("Location")
	if !strings.HasPrefix(loc, "/login?next=") {
		t.Fatalf("redirect location=%q", loc)
	}
}

func TestAlbumRoot_RedirectsHome(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	alb := []config.Album{}
	h := newHandler(t, root, cache, alb, &NoAuth{})

	rr := get(h, "/album", "")
	if rr.Code != http.StatusSeeOther && rr.Code != http.StatusNotFound {
		t.Fatalf("status=%d", rr.Code)
	}
}

func TestIndex_AfterLogin_UsesDirectAlbumLinks(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	alb := []config.Album{
		{Key: "priv", Name: "Private", Dir: "private", RequireLogin: true},
	}
	auth := &stubAuth{users: map[string]string{"alice": "pw"}}
	h := newHandler(t, root, cache, alb, auth)

	// Login
	csrfCookie, token := getCSRF(t, h, "")
	rr := postFormWithCookie(h, "/login", url.Values{
		"username": {"alice"},
		"password": {"pw"},
		"csrf":     {token},
	}, csrfCookie)

	if rr.Code != http.StatusSeeOther {
		t.Fatalf("login status=%d", rr.Code)
	}
	var sessCookie string
	for _, c := range rr.Header().Values("Set-Cookie") {
		if strings.HasPrefix(c, "gal_sess=") {
			sessCookie = strings.Split(c, ";")[0]
			break
		}
	}
	if sessCookie == "" {
		t.Fatal("session cookie not found")
	}

	// Index nach Login: Link direkt auf /album/<key>, KEIN /login?next=
	rr = get(h, "/", sessCookie)
	if rr.Code != 200 {
		t.Fatalf("index status=%d", rr.Code)
	}
	html := body(rr)
	if !strings.Contains(html, `href="/album/priv"`) {
		t.Fatalf("expected direct album link, got: %s", html)
	}
	if strings.Contains(html, `/login?next=`) {
		t.Fatalf("unexpected login redirect link in index after login")
	}
}

func TestAllowUsers_GatesAccess(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	alb := []config.Album{{
		Key: "priv", Name: "priv", Dir: "private",
		Public: false, RequireLogin: true, AllowUsers: []string{"alice"},
	}}
	h := newHandler(t, root, cache, alb, nil)

	// bob ist eingeloggt, steht aber nicht in allow_users -> 403
	req := httptest.NewRequest("GET", "/album/priv", nil)
	setTestSession(Instance().sess, req, "bob", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("want 403 for bob, got %d", rr.Code)
	}

	// alice ist erlaubt -> 200
	req2 := httptest.NewRequest("GET", "/album/priv", nil)
	setTestSession(Instance().sess, req2, "alice", nil)
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("want 200 for alice, got %d", rr2.Code)
	}
}
