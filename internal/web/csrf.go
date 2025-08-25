package web

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"time"
)

const csrfCookie = "gal_csrf"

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

func (s *Server) verifyCSRF(r *http.Request, formToken string) bool {
	if formToken == "" {
		return false
	}
	c, err := r.Cookie(csrfCookie)
	if err != nil {
		return false
	}
	return c.Value == formToken
}
