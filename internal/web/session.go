package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type Session struct {
	User   string   `json:"u"`
	Groups []string `json:"g,omitempty"`
	Exp    int64    `json:"e"`
}

type SessionManager struct {
	key        []byte
	cookieName string
}

func NewSessionManager(secret, cookieName string) *SessionManager {
	if cookieName == "" {
		cookieName = "gal_sess"
	}
	return &SessionManager{key: []byte(secret), cookieName: cookieName}
}

func (m *SessionManager) Set(w http.ResponseWriter, r *http.Request, s Session) {
	raw, _ := json.Marshal(s)
	sig := sign(m.key, raw)
	val := base64.RawURLEncoding.EncodeToString(append(raw, sig...))
	http.SetCookie(w, &http.Cookie{
		Name:     m.cookieName,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
		MaxAge:   24 * 3600,
	})
}

func (m *SessionManager) Clear(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     m.cookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
		MaxAge:   -1,
	})
}

func (m *SessionManager) CurrentUser(r *http.Request) (string, []string) {
	c, err := r.Cookie(m.cookieName)
	if err != nil {
		return "", nil
	}
	data, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(data) < 32 {
		return "", nil
	}
	raw := data[:len(data)-32]
	sig := data[len(data)-32:]
	if !hmac.Equal(sig, sign(m.key, raw)) {
		return "", nil
	}
	var s Session
	if json.Unmarshal(raw, &s) != nil || time.Now().Unix() > s.Exp {
		return "", nil
	}
	return s.User, s.Groups
}

func sign(key, raw []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(raw)
	sum := h.Sum(nil)
	return sum[:32]
}

func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	xfp := r.Header.Get("X-Forwarded-Proto")
	return strings.EqualFold(xfp, "https")
}
