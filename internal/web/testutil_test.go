package web

import (
	"net/http"
	"net/http/httptest"
)

// setTestSession setzt ein gültiges Session-Cookie auf die Request.
// Nutzt den echten SessionManager, damit Signatur/Expiry korrekt sind.
func setTestSession(sm *SessionManager, r *http.Request, user string, groups []string) {
	rr := httptest.NewRecorder()
	sm.Set(rr, r, Session{User: user, Groups: groups})
	for _, c := range rr.Result().Cookies() {
		r.AddCookie(c)
	}
}
