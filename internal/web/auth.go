// Auth-Integrationsschicht für den Web-Server.
// Bietet ein generisches Interface und einen Named-Wrapper mit Metriken/Logs.
package web

import (
	"time"

	"example.com/gallery/internal/logx"
	"example.com/gallery/internal/metrics"
)

// Authenticator liefert bei erfolgreichem Match (user!= "") Gruppen und nil-Error.
// Bei „kein Treffer“ wird ("", nil, nil) erwartet, Fehler signalisieren echte Ausfälle.
type Authenticator interface {
	Authenticate(username, password string) (string, []string, error)
}

// NoAuth implementiert einen Authenticator ohne Treffer.
type NoAuth struct{}

func (NoAuth) Authenticate(username, password string) (string, []string, error) {
	return "", nil, nil
}

// namedAuth dekoriert ein Backend mit Logging und Prometheus-Zählung.
type namedAuth struct {
	name string
	a    Authenticator
	l    *logx.Logger
}

// Named verpackt ein Auth-Backend mit Backend-Namen für Logs/Metriken.
func Named(name string, a Authenticator) Authenticator {
	return &namedAuth{name: name, a: a, l: logx.Module("auth")}
}

// Authenticate ruft das echte Backend auf und protokolliert Ergebnis + Dauer.
func (n *namedAuth) Authenticate(username, password string) (string, []string, error) {
	start := time.Now()
	u, g, err := n.a.Authenticate(username, password)
	dur := time.Since(start)

	if err != nil {
		n.l.Warnf(`backend=%s user=%q err=%v dur=%s`, n.name, username, err, dur)
		metrics.RecordAuthBackend(n.name, "error")
		return "", nil, err
	}
	if u != "" {
		n.l.Infof(`backend=%s user=%q ok groups=%d dur=%s`, n.name, u, len(g), dur)
		metrics.RecordAuthBackend(n.name, "ok")
		return u, g, nil
	}
	n.l.Debugf(`backend=%s user=%q nomatch dur=%s`, n.name, username, dur)
	metrics.RecordAuthBackend(n.name, "nomatch")
	return "", nil, nil
}
