package htpasswd

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tg123/go-htpasswd"

	"example.com/gallery/internal/config"
	"example.com/gallery/internal/logx"
)

type Auth struct {
	path string
	db   *htpasswd.File
	log  *logx.Logger

	users  map[string]string // user -> raw hash
	loaded time.Time
}

func New(cfg config.HTPasswd) (*Auth, error) {
	if cfg.Path == "" {
		return nil, fmt.Errorf("htpasswd.path required")
	}
	db, err := htpasswd.New(cfg.Path, htpasswd.DefaultSystems, nil)
	if err != nil {
		return nil, err
	}
	a := &Auth{
		path:  cfg.Path,
		db:    db,
		log:   logx.Module("htpasswd"),
		users: make(map[string]string),
	}
	if err := a.loadIndex(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *Auth) Name() string { return "htpasswd" }

func (a *Auth) Authenticate(username, password string) (string, []string, error) {
	if a.db == nil {
		return "", nil, fmt.Errorf("htpasswd not initialized")
	}

	// Existiert der Nutzer *in der Datei*?
	hash, ok := a.users[username]
	if !ok {
		if a.log != nil {
			a.log.Debugf(`user not found user=%q path=%q`, username, a.path)
		}
		// kein Fehler -> MultiAuth darf weitermachen
		return "", nil, nil
	}

	// Passwort prüfen
	ok = a.db.Match(username, password)
	if a.log != nil {
		if ok {
			a.log.Debugf(`match user=%q scheme=%s`, username, scheme(hash))
		} else {
			a.log.Debugf(`no match user=%q scheme=%s`, username, scheme(hash))
		}
	}
	if !ok {
		return "", nil, nil
	}
	return username, nil, nil
}

/* ---- intern ---- */

func (a *Auth) loadIndex() error {
	f, err := os.Open(a.path)
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	count := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.IndexByte(line, ':')
		if i <= 0 {
			continue
		}
		user := line[:i]
		hash := line[i+1:]
		if user != "" && hash != "" {
			a.users[user] = hash
			count++
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	a.loaded = time.Now()
	if a.log != nil {
		// kleines Inventar-Log
		a.log.Debugf(`loaded path=%q users=%d`, a.path, count)
	}
	return nil
}

func scheme(hash string) string {
	h := strings.ToLower(hash)
	switch {
	case strings.HasPrefix(h, "$2y$"), strings.HasPrefix(h, "$2a$"), strings.HasPrefix(h, "$2b$"):
		return "bcrypt"
	case strings.HasPrefix(h, "$apr1$"):
		return "apr1"
	case strings.HasPrefix(h, "{sha}"):
		return "sha"
	default:
		// sehr alte oder unbekannte Varianten (crypt, md5-crypt, etc.)
		return "unknown"
	}
}
