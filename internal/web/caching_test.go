package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"bodsch.me/gallery/internal/config"
)

// Prüft ETag/If-None-Match (→304) und Cache-Control für /files und /thumbs.
func TestCaching_ETag_And_CacheControl(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	writeJPEG(t, filepath.Join(root, "octoops", "a.jpg"), 128, 96)

	albs := []config.Album{{Key: "OctoOps", Name: "OctoOps", Dir: "octoops", Public: true}}
	ts := httptest.NewServer(e2eNewHandler(t, root, cache, albs))
	defer ts.Close()
	client := noRedirectClient()

	for _, p := range []string{"/files/OctoOps/a.jpg", "/thumbs/OctoOps/a.jpg"} {
		// 1) Erst-Request: 200 + ETag + Cache-Control
		resp, err := client.Get(ts.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status=%d, want 200", p, resp.StatusCode)
		}
		etag := resp.Header.Get("Etag")
		if etag == "" {
			t.Errorf("%s: missing ETag header", p)
		}
		if resp.Header.Get("Cache-Control") == "" {
			t.Errorf("%s: missing Cache-Control header", p)
		}

		// 2) Bedingter Request mit passendem ETag → 304 Not Modified
		req, _ := http.NewRequest("GET", ts.URL+p, nil)
		req.Header.Set("If-None-Match", etag)
		resp2, err := client.Do(req)
		if err != nil {
			t.Fatalf("conditional GET %s: %v", p, err)
		}
		resp2.Body.Close()
		if resp2.StatusCode != http.StatusNotModified {
			t.Errorf("%s: conditional request status=%d, want 304", p, resp2.StatusCode)
		}
	}
}
