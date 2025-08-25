package htpasswd

import (
	"fmt"

	"github.com/tg123/go-htpasswd"

	"example.com/gallery/internal/config"
	"example.com/gallery/internal/logx"
)

// Schlankes Backend ohne Gruppen
type Auth struct {
	db  *htpasswd.File
	log *logx.Logger
}

func New(cfg config.HTPasswd) (*Auth, error) {
	if cfg.Path == "" {
		return nil, fmt.Errorf("htpasswd.path required")
	}
	db, err := htpasswd.New(cfg.Path, htpasswd.DefaultSystems, nil)
	if err != nil {
		return nil, err
	}
	return &Auth{db: db, log: logx.Module("htpasswd")}, nil
}

func (a *Auth) Authenticate(username, password string) (string, []string, error) {
	if a.db == nil {
		return "", nil, fmt.Errorf("htpasswd not initialized")
	}
	if !a.db.Match(username, password) {
		// ungültig → KEIN Fehler
		return "", nil, nil
	}
	return username, nil, nil
}
