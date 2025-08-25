package metrics

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuthBackendMetric(t *testing.T) {
	Init()
	RecordAuthBackend("htpasswd", "ok")
	RecordAuthBackend("ldap", "nomatch")
	RecordAuthBackend("ldap", "error")

	rr := httptest.NewRecorder()
	Handler().ServeHTTP(rr, httptest.NewRequest("GET", "/metrics", nil))
	if rr.Code != 200 {
		t.Fatalf("metrics status=%d", rr.Code)
	}
	out, _ := io.ReadAll(rr.Body)
	text := string(out)

	want1 := `gallery_auth_backend_total{backend="htpasswd",result="ok"} 1`
	want2 := `gallery_auth_backend_total{backend="ldap",result="nomatch"} 1`
	want3 := `gallery_auth_backend_total{backend="ldap",result="error"} 1`
	for _, w := range []string{want1, want2, want3} {
		if !strings.Contains(text, w) {
			t.Fatalf("missing metric line: %q\n---\n%s", w, text)
		}
	}
}
