// CSRF-Hilfen: Double-Submit-Cookie für das Login-Formular.
package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"time"
)

const csrfCookie = "gal_csrf"

// issueCSRF erzeugt ein neues Token und setzt das CSRF-Cookie.
func (s *Server) issueCSRF(w http.ResponseWriter, r *http.Request) string {
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	token := hex.EncodeToString(buf)

	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
		MaxAge:   int((20 * time.Minute).Seconds()),
	})
	return token
}

// verifyCSRF vergleicht Token aus Form mit dem CSRF-Cookie.
func (s *Server) verifyCSRF(r *http.Request, formToken string) bool {
	if formToken == "" {
		return false
	}
	c, err := r.Cookie(csrfCookie)
	if err != nil || c.Value == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(formToken)) == 1
}
