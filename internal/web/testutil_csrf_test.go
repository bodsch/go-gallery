package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func getCSRF(t *testing.T, h http.Handler, next string) (cookie string, token string) {
	t.Helper()
	u := "/login"
	if next != "" {
		u = u + "?next=" + url.QueryEscape(next)
	}
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, u, nil)
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /login status=%d", rr.Code)
	}
	for _, c := range rr.Header().Values("Set-Cookie") {
		if strings.HasPrefix(c, "gal_csrf=") {
			kv := strings.SplitN(c, ";", 2)[0]
			cookie = kv
			token = strings.TrimPrefix(kv, "gal_csrf=")
			break
		}
	}
	if cookie == "" || token == "" {
		t.Fatal("missing CSRF cookie/token")
	}
	return cookie, token
}

func postFormWithCookie(h http.Handler, path string, vals url.Values, cookie string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(vals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	h.ServeHTTP(rr, req)
	return rr
}
