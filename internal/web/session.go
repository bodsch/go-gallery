// Session-Management: HMAC-signiertes Cookie mit MaxAge, Idle-Timeout,
// optionalem Rolling-Idle und „RenewBefore“-Reissue kurz vor Ablauf.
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

// Session ist der Cookie-Inhalt. Zeitfelder in Unix-Sekunden.
type Session struct {
	User   string   `json:"u"`              // Nutzername
	Groups []string `json:"g,omitempty"`    // Gruppen
	Iat    int64    `json:"iat"`            // issued-at
	Exp    int64    `json:"exp"`            // absolute Expiry
	Last   int64    `json:"last,omitempty"` // letzter Zugriff (für Idle-Timeout)
}

// SessionOptions steuert Lebensdauern und Erneuerungsverhalten.
type SessionOptions struct {
	MaxAge      time.Duration // absolute Lebensdauer
	IdleTimeout time.Duration // Inaktivitätsfenster
	RenewBefore time.Duration // Reissue kurz vor Expiry
	RollingIdle bool          // Idle bei jedem Request verlängern
}

// SessionManager kapselt Cookie-Erzeugung/Prüfung und Option-Handling.
type SessionManager struct {
	keys       [][]byte
	cookieName string
	opts       SessionOptions
}

// NewSessionManager erzeugt einen Manager mit Secret und Cookie-Namen.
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

// SetOptions überschreibt die Default-Optionen zur Laufzeit.
func (m *SessionManager) SetOptions(o SessionOptions) { m.opts = o }

// AddAcceptKey erlaubt Key-Rotation: alter Key wird weiter zum Verifizieren akzeptiert.
func (m *SessionManager) AddAcceptKey(oldSecret string) {
	if oldSecret != "" {
		m.keys = append(m.keys, []byte(oldSecret))
	}
}

// Set setzt/erneuert die Session im Cookie.
func (m *SessionManager) Set(w http.ResponseWriter, r *http.Request, s Session) {
	now := time.Now().Unix()
	if s.Iat == 0 {
		s.Iat = now
	}
	if s.Exp == 0 && m.opts.MaxAge > 0 {
		s.Exp = now + int64(m.opts.MaxAge.Seconds())
	}
	s.Last = now
	m.writeCookie(w, r, s)
}

// Clear löscht die Session (Cookie mit MaxAge -1).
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

// CurrentUser liefert User und Gruppen der gültigen Session, sonst leer.
func (m *SessionManager) CurrentUser(r *http.Request) (string, []string) {
	s, ok := m.readAndValidate(r)
	if !ok {
		return "", nil
	}
	return s.User, s.Groups
}

// MaybeRefresh erneuert die Session opportunistisch (Rolling-Idle/RenewBefore).
func (m *SessionManager) MaybeRefresh(w http.ResponseWriter, r *http.Request) (string, []string) {
	s, ok := m.readAndValidate(r)
	if !ok {
		return "", nil
	}
	if m.shouldRenew(s) {
		now := time.Now().Unix()
		if m.opts.RollingIdle && m.opts.IdleTimeout > 0 {
			s.Last = now
		}
		m.writeCookie(w, r, s)
	}
	return s.User, s.Groups
}

// readAndValidate liest und prüft Signatur/Expiry/Idle der Session.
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
	if s.Exp > 0 && now > s.Exp {
		return zero, false
	}
	if m.opts.IdleTimeout > 0 && s.Last > 0 && now-s.Last > int64(m.opts.IdleTimeout.Seconds()) {
		return zero, false
	}
	return s, true
}

// shouldRenew entscheidet, ob Reissue sinnvoll ist (RenewBefore/Rolling-Idle).
func (m *SessionManager) shouldRenew(s Session) bool {
	if m.opts.RenewBefore > 0 && s.Exp > 0 {
		if time.Until(time.Unix(s.Exp, 0)) <= m.opts.RenewBefore {
			return true
		}
	}
	if m.opts.RollingIdle && m.opts.IdleTimeout > 0 {
		if time.Since(time.Unix(s.Last, 0)) >= m.opts.IdleTimeout/2 {
			return true
		}
	}
	return false
}

// writeCookie serialisiert und signiert die Session und setzt das Cookie.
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
		MaxAge:   int(m.opts.MaxAge.Seconds()),
		Expires:  time.Now().Add(m.opts.MaxAge),
	})
}

// verify prüft die Signatur gegen alle akzeptierten Schlüssel (Key-Rotation).
func (m *SessionManager) verify(raw, sig []byte) bool {
	for _, k := range m.keys {
		if hmac.Equal(sig, sign(k, raw)) {
			return true
		}
	}
	return false
}

// sign berechnet HMAC-SHA256 und nutzt die ersten 32 Bytes als MAC.
func sign(key, raw []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(raw)
	sum := h.Sum(nil)
	return sum[:32]
}

// isHTTPS erkennt TLS/Proxy-Header für Secure-Cookies.
func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	xfp := r.Header.Get("X-Forwarded-Proto")
	return strings.EqualFold(xfp, "https")
}
