package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"bodsch.me/gallery/internal/config"
)

// Regressionstest fuer die Access-Control-Luecke: /files/ und /thumbs/ eines
// PRIVATEN Albums duerfen anonym NICHT ausgeliefert werden, fuer berechtigte
// eingeloggte Nutzer hingegen schon.
func TestE2E_PrivateAlbumFiles_AccessControl(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	writeJPEG(t, filepath.Join(root, "privdir", "secret.jpg"), 64, 64)

	albs := []config.Album{{
		Key: "priv", Name: "priv", Dir: "privdir",
		Public: false, RequireLogin: true,
	}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	client := noRedirectClient()

	// 1) anonym -> Datei darf NICHT 200 sein
	for _, p := range []string{"/files/priv/secret.jpg", "/thumbs/priv/secret.jpg"} {
		resp, err := client.Get(ts.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("anonymous access to private %s returned 200 (access-control bypass)", p)
		}
	}

	// 2) eingeloggter, berechtigter Nutzer -> 200
	req := httptest.NewRequest("GET", "/files/priv/secret.jpg", nil)
	setTestSession(Instance().sess, req, "alice", nil)
	rr := httptest.NewRecorder()
	Instance().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("logged-in user should get file, got %d", rr.Code)
	}
}

// Szenario "Bodo": public: true (in Übersicht sichtbar) + require_login/allow_users.
// Anonym darf weder die Album-Seite noch die Bilder geöffnet werden; ein
// berechtigter, eingeloggter Nutzer schon.
func TestE2E_PublicButRequireLogin_GatedAccess(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	writeJPEG(t, filepath.Join(root, "bodo", "img.jpg"), 48, 48)

	albs := []config.Album{{
		Key: "Bodo", Name: "Bodo", Dir: "bodo",
		Public: true, RequireLogin: true, AllowUsers: []string{"bodsch"},
	}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()
	client := noRedirectClient()

	// In der Übersicht gelistet (public)
	resp, err := client.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(bodyBytes), "/album/Bodo") {
		t.Errorf("public album 'Bodo' should be listed in overview")
	}

	// Anonym: Album-Seite -> Redirect auf Login (kein 200)
	resp, _ = client.Get(ts.URL + "/album/Bodo")
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Errorf("anonymous should NOT open /album/Bodo (got 200)")
	}

	// Anonym: Bilder/Thumbs -> nicht 200
	for _, p := range []string{"/files/Bodo/img.jpg", "/thumbs/Bodo/img.jpg"} {
		resp, _ = client.Get(ts.URL + p)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("anonymous access to %s returned 200 (must require login)", p)
		}
	}

	// Eingeloggter, berechtigter Nutzer -> 200 auf Datei
	req := httptest.NewRequest("GET", "/files/Bodo/img.jpg", nil)
	setTestSession(Instance().sess, req, "bodsch", nil)
	rr := httptest.NewRecorder()
	Instance().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("allowed user should get file, got %d", rr.Code)
	}

	// Eingeloggter, NICHT berechtigter Nutzer -> kein 200
	req2 := httptest.NewRequest("GET", "/files/Bodo/img.jpg", nil)
	setTestSession(Instance().sess, req2, "eve", nil)
	rr2 := httptest.NewRecorder()
	Instance().ServeHTTP(rr2, req2)
	if rr2.Code == http.StatusOK {
		t.Fatalf("non-allowed user must not get file, got 200")
	}
}

// Unbekannter Album-Key darf keine beliebigen Dateien unter root ausliefern.
func TestE2E_UnknownAlbumFiles_Denied(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	writeJPEG(t, filepath.Join(root, "loose.jpg"), 32, 32) // Datei direkt unter root

	albs := []config.Album{{Key: "pub", Name: "pub", Dir: "pubdir", Public: true}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	// "loose.jpg" gehoert zu keinem Album -> firstSegment("loose.jpg")="loose.jpg"
	resp, err := noRedirectClient().Get(ts.URL + "/files/loose.jpg")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("file under root without album mapping was served (status 200)")
	}
}

func TestSafeJoin(t *testing.T) {
	root := t.TempDir()
	// eine echte Datei anlegen
	writeJPEG(t, filepath.Join(root, "sub", "ok.jpg"), 8, 8)

	cases := []struct {
		rel  string
		want bool
	}{
		{"sub/ok.jpg", true},
		{"../../etc/passwd", false},
		{"sub/../../../etc/passwd", false},
		{"/etc/passwd", false}, // absoluter Pfad -> nach Join relativ zu root, existiert nicht
		{"..", false},
		{"sub/does-not-exist.jpg", false},
	}
	for _, c := range cases {
		_, ok := safeJoin(root, c.rel)
		if ok != c.want {
			t.Errorf("safeJoin(root, %q) ok=%v, want %v", c.rel, ok, c.want)
		}
	}
}

func TestSafeRedirectTarget(t *testing.T) {
	cases := map[string]string{
		"":                  "/",
		"/album/x":          "/album/x",
		"/album/x?p=1":      "/album/x?p=1",
		"//evil.com":        "/",
		"/\\evil.com":       "/",
		"https://evil.com":  "/",
		"http://evil.com":   "/",
		"evil.com":          "/",
		"/ok\r\nSet-Cookie": "/",
	}
	for in, want := range cases {
		if got := safeRedirectTarget(in); got != want {
			t.Errorf("safeRedirectTarget(%q) = %q, want %q", in, got, want)
		}
	}
}
