package web

import (
	"time"

	"example.com/gallery/internal/logx"
	"example.com/gallery/internal/metrics"
)

// Einheitliche Signatur: bei „kein Treffer“ -> ("", nil, nil).
type Authenticator interface {
	Authenticate(username, password string) (string, []string, error)
}

type NoAuth struct{}

func (NoAuth) Authenticate(username, password string) (string, []string, error) {
	return "", nil, nil
}

// Named-Wrapper: loggt Treffer/No-Match/Fehler + schreibt Metriken
type namedAuth struct {
	name string
	a    Authenticator
	l    *logx.Logger
}

func Named(name string, a Authenticator) Authenticator {
	return &namedAuth{name: name, a: a, l: logx.Module("auth")}
}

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
