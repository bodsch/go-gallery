package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"bodsch.me/gallery/internal/config"
)

// --- canAccess Matrix ---

func TestCanAccess_Matrix(t *testing.T) {
	al := func(a config.Album) config.Album { return a }

	cases := []struct {
		name   string
		album  config.Album
		user   string
		groups []string
		want   bool
	}{
		{"public anon", al(config.Album{Public: true}), "", nil, true},
		{"require_login anon", al(config.Album{RequireLogin: true}), "", nil, false},
		{"require_login user", al(config.Album{RequireLogin: true}), "alice", nil, true},
		{"require_groups miss", al(config.Album{RequireGroups: []string{"admins"}}), "alice", nil, false},
		{"require_groups hit", al(config.Album{RequireGroups: []string{"admins"}}), "alice", []string{"users", "admins"}, true},
		{"allow_users hit", al(config.Album{AllowUsers: []string{"alice"}}), "alice", nil, true},
		{"allow_users miss", al(config.Album{AllowUsers: []string{"alice"}}), "bob", []string{"admins"}, false},
		{"allow_users overrides groups", al(config.Album{AllowUsers: []string{"alice"}, RequireGroups: []string{"admins"}}), "alice", nil, true},
		// public + Beschränkung: NICHT frei zugänglich (public steuert nur die Übersicht)
		{"public+require_login anon", al(config.Album{Public: true, RequireLogin: true}), "", nil, false},
		{"public+require_login user", al(config.Album{Public: true, RequireLogin: true}), "alice", nil, true},
		{"public+allow_users miss", al(config.Album{Public: true, RequireLogin: true, AllowUsers: []string{"bodsch"}}), "eve", nil, false},
		{"public+allow_users hit", al(config.Album{Public: true, RequireLogin: true, AllowUsers: []string{"bodsch"}}), "bodsch", nil, true},
	}

	for _, tc := range cases {
		if got := canAccess(tc.user, tc.groups, tc.album); got != tc.want {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

// --- canList: Sichtbarkeit in der Übersicht ---

func TestCanList_PublicWithLogin_VisibleButGated(t *testing.T) {
	// public + require_login: in der Übersicht sichtbar, aber Zugriff erst nach Login.
	al := config.Album{Public: true, RequireLogin: true, AllowUsers: []string{"bodsch"}}
	if !canList("", nil, al) {
		t.Fatalf("public album should be listed for anonymous users")
	}
	if canAccess("", nil, al) {
		t.Fatalf("public+require_login album must NOT be accessible anonymously")
	}
}

// --- RequireGroups → 403 ---

func TestAlbum_Forbidden_RequireGroup(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	alb := []config.Album{
		{Key: "priv", Name: "Private", Dir: "private", RequireGroups: []string{"admins"}},
	}
	auth := &stubAuth{users: map[string]string{"alice": "pw"}} // keine Gruppen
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
	// Album ohne passende Gruppe → 403
	rr = get(h, "/album/priv", firstCookie(rr, "gal_sess"))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("album status=%d want 403", rr.Code)
	}
}

// --- Logout löscht Cookie und schützt Album ---

func TestLogout_ClearsCookie_And_ProtectsAlbum(t *testing.T) {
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
	c := firstCookie(rr, "gal_sess")
	if c == "" {
		t.Fatal("no session cookie")
	}
	// Logout
	rr = get(h, "/logout", c)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("logout status=%d", rr.Code)
	}
	set := strings.Join(rr.Header().Values("Set-Cookie"), " ")
	if !strings.Contains(set, "gal_sess=") || !(strings.Contains(set, "Max-Age=0") || strings.Contains(set, "Max-Age=-1")) {
		t.Fatalf("logout did not clear cookie: %q", set)
	}
	// Zugriff ohne Cookie → Redirect zu Login
	rr = get(h, "/album/priv", "")
	if rr.Code != http.StatusSeeOther || !strings.HasPrefix(rr.Header().Get("Location"), "/login?next=") {
		t.Fatalf("after logout expected redirect to login, got %d loc=%q", rr.Code, rr.Header().Get("Location"))
	}
}

// Helper: erste Cookie-Zeile extrahieren (aus server_test.go nutzbar)
func firstCookie(rr interface{ Header() http.Header }, name string) string {
	for _, c := range rr.Header().Values("Set-Cookie") {
		if strings.HasPrefix(c, name+"=") {
			return strings.Split(c, ";")[0]
		}
	}
	return ""
}
