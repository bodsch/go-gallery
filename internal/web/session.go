package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"example.com/gallery/internal/logx"
)

type Session struct {
	User   string   `json:"u"`
	Groups []string `json:"g,omitempty"`
	Exp    int64    `json:"e"`
}

type SessionManager struct {
	key        []byte
	cookieName string
	log        *logx.Logger
}

func NewSessionManager(secret, cookieName string) *SessionManager {
	if cookieName == "" {
		cookieName = "gal_sess"
	}
	return &SessionManager{
		key:        []byte(secret),
		cookieName: cookieName,
		log:        logx.Module("session"),
	}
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
		Expires:  time.Unix(s.Exp, 0),
		MaxAge:   int(time.Until(time.Unix(s.Exp, 0)).Seconds()),
	})
	m.log.Debugf("set user=%q exp=%d", s.User, s.Exp)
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
	m.log.Debugf("clear")
}

func (m *SessionManager) CurrentUser(r *http.Request) (string, []string) {
	c, err := r.Cookie(m.cookieName)
	if err != nil || c.Value == "" {
		if err != nil {
			m.log.Debugf("no cookie: %v", err)
		}
		return "", nil
	}
	data, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(data) < 32 {
		m.log.Debugf("bad cookie encoding or len<32")
		return "", nil
	}
	raw := data[:len(data)-32]
	sig := data[len(data)-32:]
	if !hmac.Equal(sig, sign(m.key, raw)) {
		m.log.Debugf("sig mismatch")
		return "", nil
	}
	var s Session
	if json.Unmarshal(raw, &s) != nil {
		m.log.Debugf("unmarshal failed")
		return "", nil
	}
	now := time.Now().Unix()
	if now > s.Exp {
		m.log.Debugf("expired user=%q now=%d exp=%d", s.User, now, s.Exp)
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
