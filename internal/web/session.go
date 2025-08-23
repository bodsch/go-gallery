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
	Iat    int64    `json:"iat"`            // issued-at (unix)
	Exp    int64    `json:"exp"`            // absolute expiry (unix)
	Last   int64    `json:"last,omitempty"` // last activity (unix)
}

type SessionOptions struct {
	MaxAge      time.Duration // absolute Lebenszeit, z.B. 24h
	IdleTimeout time.Duration // Inaktivitäts-Timeout, z.B. 30m
	RenewBefore time.Duration // Cookie frühzeitig erneuern, z.B. 5m vor Exp
	RollingIdle bool          // bei Aktivität Last aktualisieren (Exp bleibt hart)
}

type SessionManager struct {
	keys       [][]byte // keys[0] zum Signieren, rest akzeptiert für Rotation
	cookieName string
	opts       SessionOptions
}

// Defaults: 24h MaxAge, 30m Idle, 5m Renew
func NewSessionManager(secret, cookieName string) *SessionManager {
	if cookieName == "" {
		cookieName = "gal_sess"
	}
	return &SessionManager{
		keys:       [][]byte{[]byte(secret)},
		cookieName: cookieName,
		opts: SessionOptions{
			MaxAge:      24 * time.Hour,
			IdleTimeout: 30 * time.Minute,
			RenewBefore: 5 * time.Minute,
			RollingIdle: true,
		},
	}
}

func (m *SessionManager) SetOptions(o SessionOptions) {
	// 0-Werte bedeuten „aus“
	m.opts = o
}

func (m *SessionManager) AddAcceptKey(oldSecret string) {
	if oldSecret == "" {
		return
	}
	m.keys = append(m.keys, []byte(oldSecret))
}

func (m *SessionManager) Set(w http.ResponseWriter, r *http.Request, s Session) {
	now := time.Now().Unix()
	if s.Iat == 0 {
		s.Iat = now
	}
	if s.Exp == 0 && m.opts.MaxAge > 0 {
		s.Exp = now + int64(m.opts.MaxAge.Seconds())
	}
	// bei Login immer Last setzen
	s.Last = now
	m.writeCookie(w, r, s)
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

// CurrentUser: nur lesen/prüfen. Keine Erneuerung.
func (m *SessionManager) CurrentUser(r *http.Request) (string, []string) {
	s, ok := m.readAndValidate(r)
	if !ok {
		return "", nil
	}
	return s.User, s.Groups
}

// MaybeRefresh: prüft und erneuert bei Bedarf das Cookie (Idle/RenewBefore).
func (m *SessionManager) MaybeRefresh(w http.ResponseWriter, r *http.Request) (string, []string) {
	s, ok := m.readAndValidate(r)
	if !ok {
		return "", nil
	}
	if m.shouldRenew(s) {
		// Rolling Idle: Last aktualisieren, Exp bleibt als absolute Obergrenze.
		now := time.Now().Unix()
		if m.opts.RollingIdle && m.opts.IdleTimeout > 0 {
			s.Last = now
		}
		// Frühzeitige Erneuerung: Exp NICHT hochsetzen → absolute Lebenszeit bleibt hart.
		m.writeCookie(w, r, s)
	}
	return s.User, s.Groups
}

// --- intern ---

func (m *SessionManager) readAndValidate(r *http.Request) (Session, bool) {
	var zero Session

	c, err := r.Cookie(m.cookieName)
	if err != nil || c.Value == "" {
		return zero, false
	}
	data, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(data) < 32 {
		return zero, false
	}
	raw := data[:len(data)-32]
	sig := data[len(data)-32:]

	if !m.verify(raw, sig) {
		return zero, false
	}
	var s Session
	if json.Unmarshal(raw, &s) != nil {
		return zero, false
	}
	now := time.Now().Unix()

	// absolute Expiry
	if s.Exp > 0 && now > s.Exp {
		return zero, false
	}
	// Idle Timeout
	if m.opts.IdleTimeout > 0 && s.Last > 0 && now-s.Last > int64(m.opts.IdleTimeout.Seconds()) {
		return zero, false
	}
	return s, true
}

func (m *SessionManager) shouldRenew(s Session) bool {
	if m.opts.RenewBefore > 0 && s.Exp > 0 {
		remain := time.Until(time.Unix(s.Exp, 0))
		if remain <= m.opts.RenewBefore {
			return true
		}
	}
	if m.opts.RollingIdle && m.opts.IdleTimeout > 0 {
		// Erneuern, sobald > Hälfte der Idle-Zeit verbraucht ist
		elapsed := time.Since(time.Unix(s.Last, 0))
		if elapsed >= m.opts.IdleTimeout/2 {
			return true
		}
	}
	return false
}

func (m *SessionManager) writeCookie(w http.ResponseWriter, r *http.Request, s Session) {
	raw, _ := json.Marshal(s)
	sig := sign(m.keys[0], raw)
	val := base64.RawURLEncoding.EncodeToString(append(raw, sig...))
	http.SetCookie(w, &http.Cookie{
		Name:     m.cookieName,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
		// Browserseitige Haltbarkeit. Serverseitig gilt zusätzlich Exp/Idle.
		MaxAge:  int(m.opts.MaxAge.Seconds()),
		Expires: time.Now().Add(m.opts.MaxAge),
	})
}

func (m *SessionManager) verify(raw, sig []byte) bool {
	// Try primary + any old keys
	for _, k := range m.keys {
		if hmac.Equal(sig, sign(k, raw)) {
			return true
		}
	}
	return false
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
