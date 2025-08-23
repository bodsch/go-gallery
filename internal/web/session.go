package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"example.com/gallery/internal/logx"
	"example.com/gallery/internal/metrics"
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

	mu     sync.Mutex
	active map[string]int64 // user -> exp (approx)
}

func NewSessionManager(secret, cookieName string) *SessionManager {
	if cookieName == "" {
		cookieName = "gal_sess"
	}
	return &SessionManager{
		key:        []byte(secret),
		cookieName: cookieName,
		log:        logx.Module("session"),
		active:     make(map[string]int64),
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
	m.mu.Lock()
	m.active[s.User] = s.Exp
	metrics.SetActiveSessions(len(m.active))
	m.mu.Unlock()
}

func (m *SessionManager) Clear(w http.ResponseWriter, r *http.Request) {
	u, _ := m.CurrentUser(r)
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
	if u != "" {
		m.mu.Lock()
		delete(m.active, u)
		metrics.SetActiveSessions(len(m.active))
		m.mu.Unlock()
	}
}

func (m *SessionManager) CurrentUser(r *http.Request) (string, []string) {
	c, err := r.Cookie(m.cookieName)
	if err != nil || c.Value == "" {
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
	if json.Unmarshal(raw, &s) != nil {
		return "", nil
	}
	now := time.Now().Unix()
	if now > s.Exp {
		// abgelaufene aktiv-Map säubern (best-effort)
		m.mu.Lock()
		if exp, ok := m.active[s.User]; ok && exp <= now {
			delete(m.active, s.User)
			metrics.SetActiveSessions(len(m.active))
		}
		m.mu.Unlock()
		return "", nil
	}
	// refresh approx-Map (optional)
	m.mu.Lock()
	m.active[s.User] = s.Exp
	metrics.SetActiveSessions(len(m.active))
	m.mu.Unlock()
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
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
