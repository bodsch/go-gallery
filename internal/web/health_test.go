package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"example.com/gallery/internal/config"
)

func TestHealthz_OK(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	h := newHandler(t, root, cache, []config.Album{}, &NoAuth{})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct == "" || ct[:16] != "application/json" {
		t.Fatalf("content-type=%q", ct)
	}
	var m map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["ok"] != true || m["status"] != "alive" {
		t.Fatalf("body=%v", m)
	}
}

func TestReadyz_OK(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	h := newHandler(t, root, cache, []config.Album{
		{Key: "p", Name: "Public", Dir: "public", Public: true},
	}, &NoAuth{})

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d", rr.Code)
	}
	var m map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["ok"] != true || m["status"] != "ready" {
		t.Fatalf("body=%v", m)
	}
}

func TestReadyz_Degraded_MissingRoot(t *testing.T) {
	root, cache, cleanup := tmpGallery(t)
	defer cleanup()

	missing := filepath.Join(root, "does-not-exist")
	h := newHandler(t, missing, cache, []config.Album{}, &NoAuth{})

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d", rr.Code)
	}
	var m map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["ok"] != false || m["status"] != "degraded" {
		t.Fatalf("body=%v", m)
	}
}
