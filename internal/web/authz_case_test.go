package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"bodsch.me/gallery/internal/config"
)

// TestE2E_GroupMatchingIsCaseInsensitive is the LDAP case, over the real HTTP
// path.
//
// A directory returns group names in whatever case it stores them. An operator
// writes "require_groups: [admins]" and the directory reports "Admins", so an
// exact comparison found no intersection and the album stayed shut for a user
// who was in the group — with a configuration that matched the documentation,
// because internal/albums says the comparison is case-insensitive and was the
// version nobody ran.
//
// This test lives here rather than only in internal/albums because the unit test
// there would keep passing if this handler went back to comparing exactly.
func TestE2E_GroupMatchingIsCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "gated"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	albs := []config.Album{{
		Key: "gate", Name: "gate", Dir: "gated",
		Public: false, RequireLogin: true,
		RequireGroups: []string{"admins"},
	}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	// The group as the directory spells it.
	req := httptest.NewRequest("GET", "/album/gate", nil)
	setTestSession(Instance().sess, req, "bob", []string{"Admins"})
	rr := httptest.NewRecorder()
	Instance().ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf(`group "Admins" against require_groups ["admins"] = %d, want 200; `+
			`a member of the required group is locked out`, rr.Code)
	}
}

// The same for allow_users, and the guard against the fix going too far: a
// different name is still a different name.
func TestE2E_AllowUsersIsCaseInsensitiveButNotLoose(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "only-alice"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	albs := []config.Album{{
		Key: "oa", Name: "oa", Dir: "only-alice",
		Public: false, RequireLogin: true,
		AllowUsers: []string{"Alice"},
	}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	t.Run("the same name in another case is let in", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/album/oa", nil)
		setTestSession(Instance().sess, req, "alice", nil)
		rr := httptest.NewRecorder()
		Instance().ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Errorf(`user "alice" against allow_users ["Alice"] = %d, want 200`, rr.Code)
		}
	})

	t.Run("a different name is still refused", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/album/oa", nil)
		setTestSession(Instance().sess, req, "alicia", nil)
		rr := httptest.NewRecorder()
		Instance().ServeHTTP(rr, req)

		if rr.Code != http.StatusForbidden {
			t.Errorf(`user "alicia" against allow_users ["Alice"] = %d, want 403 — `+
				`case-insensitive must not mean "matches anything"`, rr.Code)
		}
	})
}

// TestE2E_CaseInsensitiveMatchingReachesTheFileHandler: the album page and the
// image files are two separate handlers, and only the second one serves the
// photographs. A rule applied to one and not the other is the failure mode worth
// a test of its own — either the album opens and its images 403, or the album
// refuses while the images are served to anyone who guesses a URL.
func TestE2E_CaseInsensitiveMatchingReachesTheFileHandler(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	dir := filepath.Join(root, "gated")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "photo.jpg"), []byte("not really a jpeg"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	albs := []config.Album{{
		Key: "gate", Name: "gate", Dir: "gated",
		Public: false, RequireLogin: true,
		RequireGroups: []string{"admins"},
	}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()

	t.Run("a member of the group, spelled differently, gets the file", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/files/gate/photo.jpg", nil)
		setTestSession(Instance().sess, req, "bob", []string{"ADMINS"})
		rr := httptest.NewRecorder()
		Instance().ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Errorf("file request = %d, want 200", rr.Code)
		}
	})

	t.Run("someone outside the group still does not", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/files/gate/photo.jpg", nil)
		setTestSession(Instance().sess, req, "eve", []string{"guests"})
		rr := httptest.NewRecorder()
		Instance().ServeHTTP(rr, req)

		if rr.Code == http.StatusOK {
			t.Error("the file handler served an image from an album the user cannot open")
		}
	})
}
