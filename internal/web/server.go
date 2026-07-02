// Package web stellt den HTTP-Server der Galerie bereit.
// Enthält Routing, Template-Rendering, Album-/Zugriffskontrolle,
// Login/Logout inkl. CSRF und Rate-Limit sowie File/Thumb-Auslieferung.
package web

import (
	"fmt"
	"html/template"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"bodsch.me/gallery/internal/config"
	"bodsch.me/gallery/internal/logx"
	"bodsch.me/gallery/internal/metrics"
	"bodsch.me/gallery/internal/thumbs"
)

// albumStore abstrahiert den Zugriff auf konfigurierte Alben.
type albumStore interface {
	All() []config.Album
	Get(key string) (config.Album, bool)
}

// instance zeigt auf die laufende Server-Instanz (für Runtime-Updates).
var instance *Server

// Server bündelt Konfiguration, Templates, Auth, Sessions, Thumbs und Router.
type Server struct {
	cfg         config.Config
	alb         albumStore
	sess        *SessionManager
	auth        Authenticator
	authEnabled bool
	tpl         *template.Template
	log         *logx.Logger
	thumbs      *thumbs.Service
	mux         *http.ServeMux
	lim         *rateLimiter
	basePath    string
	handler     http.Handler
}

// normalizeBasePath: "" oder "/prefix" ohne trailing "/".
func normalizeBasePath(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "/" {
		return ""
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return strings.TrimRight(s, "/")
}

// NewServer initialisiert den HTTP-Handler mit sämtlichen Routen und Middleware.
// Sessions werden mit Idle-/Max-Age-/Renew-Optionen konfiguriert, Security-Header
// werden per Middleware gesetzt. Panics werden in 500-Fehler umgewandelt.
func NewServer(cfg config.Config, auth Authenticator, repo albumStore, thumbSvc *thumbs.Service) http.Handler {
	sess := NewSessionManager(cfg.Server.Secret, cfg.Server.CookieName)
	opts := SessionOptions{
		MaxAge:      cfg.SessionMaxAge(),
		IdleTimeout: cfg.SessionIdle(),
		RenewBefore: cfg.SessionRenew(),
		RollingIdle: cfg.SessionRolling(),
	}
	if opts.MaxAge > 0 || opts.IdleTimeout > 0 || opts.RenewBefore > 0 || !opts.RollingIdle {
		if opts.MaxAge == 0 {
			opts.MaxAge = 24 * time.Hour
		}
		if opts.IdleTimeout == 0 {
			opts.IdleTimeout = 30 * time.Minute
		}
		if opts.RenewBefore == 0 {
			opts.RenewBefore = 5 * time.Minute
		}
		sess.SetOptions(opts)
	}

	s := &Server{
		cfg:         cfg,
		alb:         repo,
		sess:        sess,
		auth:        auth,
		authEnabled: true,
		log:         logx.Module("web"),
		thumbs:      thumbSvc,
		mux:         http.NewServeMux(),
		lim: &rateLimiter{
			window:      10 * time.Minute,
			maxFails:    5,
			baseBackoff: 500 * time.Millisecond,
			maxBackoff:  10 * time.Second,
		},
		basePath: normalizeBasePath(cfg.Server.BasePath),
	}

	// Templates + Helper
	funcs := template.FuncMap{
		"url": func(p string) string {
			if p == "" || p[0] != '/' {
				p = "/" + p
			}
			if s.basePath == "" {
				return p
			}
			// doppelte Präfixe vermeiden
			if strings.HasPrefix(p, s.basePath+"/") || p == s.basePath {
				return p
			}
			return s.basePath + p
		},
	}
	tpl := template.New("root").Funcs(funcs)
	t, err := tpl.ParseFS(templatesFS, "templates/*.html")
	if err != nil {
		panic(err)
	}
	s.tpl = t

	// Routen
	s.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(StaticFS))))
	s.mux.HandleFunc("/", s.handleIndex)
	s.mux.HandleFunc("/album", s.handleAlbumRoot)
	s.mux.HandleFunc("/album/", s.handleAlbum)
	s.mux.HandleFunc("/login", s.handleLogin)
	s.mux.HandleFunc("/logout", s.handleLogout)
	s.mux.HandleFunc("/thumbs/", s.handleThumbs)
	s.mux.HandleFunc("/files/", s.handleFiles)
	s.mux.HandleFunc("/healthz", s.handleHealthz)
	s.mux.HandleFunc("/readyz", s.handleReadyz)
	// Debug-Endpoints geben interne Details preis (absolute Pfade, beliebiges
	// Template-Rendering) und werden daher nur bei log_level=debug registriert.
	if strings.EqualFold(cfg.Server.LogLevel, "debug") {
		s.mux.HandleFunc("/debug/albums", s.debugAlbums)
		s.mux.HandleFunc("/debug/render/", s.debugRender)
		if s.log != nil {
			s.log.Warnf("debug endpoints enabled (/debug/albums, /debug/render/) — log_level=debug")
		}
	}

	instance = s

	// Prefix-Wrapper (für /gallery-Betrieb)
	var root http.Handler = s.mux
	if s.basePath != "" {
		root = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == s.basePath {
				r2 := r.Clone(r.Context())
				r2.URL.Path = "/"
				s.mux.ServeHTTP(w, r2)
				return
			}
			if strings.HasPrefix(r.URL.Path, s.basePath+"/") {
				r2 := r.Clone(r.Context())
				r2.URL.Path = strings.TrimPrefix(r.URL.Path, s.basePath)
				if r2.URL.Path == "" {
					r2.URL.Path = "/"
				}
				s.mux.ServeHTTP(w, r2)
				return
			}
			http.NotFound(w, r)
		})
	}

	// Recover + Session-Refresh-Middleware
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if s.log != nil {
					s.log.Errorf("panic: %v", rec)
				}
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/static/"),
			p == "/metrics",
			p == "/favicon.ico",
			p == "/login":
			// keine Session-Erneuerung
		default:
			s.sess.MaybeRefresh(w, r)
		}
		root.ServeHTTP(w, r)
	})

	s.handler = WithSecurityHeaders(h, SecurityOpts{})
	return s
	// return WithSecurityHeaders(h, SecurityOpts{})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// redirect berücksichtigt basePath und vermeidet doppelte Präfixe.
func (s *Server) redirect(w http.ResponseWriter, r *http.Request, path string, code int) {
	if path == "" {
		path = "/"
	}
	if path[0] != '/' {
		path = "/" + path
	}
	if s.basePath != "" && !strings.HasPrefix(path, s.basePath) {
		path = s.basePath + path
	}
	http.Redirect(w, r, path, code)
}

// joinBase baut eine externe URL inkl. basePath.
func (s *Server) joinBase(p string) string {
	if p == "" {
		p = "/"
	}
	if p[0] != '/' {
		p = "/" + p
	}
	if s.basePath == "" || strings.HasPrefix(p, s.basePath) {
		return p
	}
	return s.basePath + p
}

// handleIndex rendert die Startseite mit allen sichtbaren Alben.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	user, groups := s.sess.CurrentUser(r)
	all := s.alb.All()

	// Filter nach Sichtbarkeit (Übersicht): öffentliche Alben immer, private
	// nur bei Zugriffsrecht. Der eigentliche Zutritt wird in handleAlbum bzw.
	// authorizeAlbumFile via canAccess geprüft.
	vis := make([]config.Album, 0, len(all))
	for _, al := range all {
		if canList(user, groups, al) {
			vis = append(vis, al)
		}
	}

	type albumView struct {
		Key          string
		Name         string
		Public       bool
		RequireLogin bool
		Locked       bool // rein für CSS/Optik
	}

	views := make([]albumView, 0, len(vis))
	for _, al := range vis {
		views = append(views, albumView{
			Key:          al.Key,
			Name:         al.Name,
			Public:       al.Public,
			RequireLogin: al.RequireLogin,
			Locked:       !al.Public,
		})
	}

	if s.log != nil && s.log.Enabled(logx.Debug) {
		keys := make([]string, 0, len(views))
		for _, v := range views {
			keys = append(keys, v.Key)
		}
		s.log.Debugf("index: visible_albums=%d keys=%v", len(views), keys)
	}
	metrics.SetVisibleAlbums(len(views))

	data := map[string]any{
		"Title":       s.cfg.Server.Title,
		"SiteTitle":   s.cfg.Server.Title,
		"User":        user,
		"Albums":      views,
		"AuthEnabled": true,
	}
	if err := s.tpl.ExecuteTemplate(w, "index.html", data); err != nil {
		if s.log != nil {
			s.log.Errorf("render index: %v", err)
		}
		http.Error(w, "template error", http.StatusInternalServerError)
	}
}

// handleAlbumRoot leitet /album auf / um.
func (s *Server) handleAlbumRoot(w http.ResponseWriter, r *http.Request) {
	s.redirect(w, r, "/", http.StatusSeeOther)
}

// handleAlbum rendert ein Album mit Pagination und optionalem Fragment-Rendering
// für Lazy-Loading. Zugriff wird pro Album geprüft.
func (s *Server) handleAlbum(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/album/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		s.redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	key := rest

	al, ok := s.alb.Get(key)
	if !ok {
		if s.log != nil {
			s.log.Warnf(`album: not found key=%q`, key)
		}
		http.NotFound(w, r)
		return
	}

	user, groups := s.sess.CurrentUser(r)
	if s.log != nil && s.log.Enabled(logx.Debug) {
		s.log.Debugf(`auth: user=%q groups=%v album={key=%q public=%v require_login=%v require_groups=%v allow_users=%v}`,
			user, groups, al.Key, al.Public, al.RequireLogin, al.RequireGroups, al.AllowUsers)
	}
	if !canAccess(user, groups, al) {
		if user == "" {
			next := s.joinBase(r.URL.RequestURI())
			s.redirect(w, r, "/login?next="+urlQueryEscape(next), http.StatusSeeOther)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	defPer := s.cfg.Server.PerPage
	if defPer <= 0 || defPer > 200 {
		defPer = 24
	}
	page := atoiDefault(r.URL.Query().Get("page"), 1)
	per := atoiDefault(r.URL.Query().Get("per"), defPer)
	if per <= 0 || per > 200 {
		per = defPer
	}

	root := filepath.Join(s.cfg.Server.Root, al.Dir)
	all := listImages(root)
	total := len(all)

	start := (page - 1) * per
	if start > total {
		start = total
	}
	end := start + per
	if end > total {
		end = total
	}
	items := all[start:end]

	hasNext := end < total
	hasPrev := page > 1
	nextURL, prevURL := "", ""
	if hasNext {
		nextURL = fmt.Sprintf("/album/%s?page=%d&per=%d", al.Key, page+1, per)
	}
	if hasPrev {
		prevURL = fmt.Sprintf("/album/%s?page=%d&per=%d", al.Key, page-1, per)
	}

	// Thumbs asynchron vorwärmen
	for _, it := range items {
		src := filepath.Join(root, it.RelPath)
		s.thumbs.Schedule(src)
	}

	// Fragment-Rendering für Lazy-Loading
	if r.URL.Query().Get("fragment") == "1" {
		if hasNext {
			w.Header().Set("X-Next-URL", s.joinBase(nextURL))
		} else {
			w.Header().Set("X-Next-URL", "")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := s.tpl.ExecuteTemplate(w, "album_items.html", map[string]any{"Album": al, "Items": items}); err != nil {
			if s.log != nil {
				s.log.Errorf("render album_items.html: %v", err)
			}
			http.Error(w, "template error", 500)
		}
		return
	}

	// Volle Seite
	if err := s.tpl.ExecuteTemplate(w, "album.html", map[string]any{
		"Title":       al.Name,
		"SiteTitle":   s.cfg.Server.Title,
		"User":        user,
		"Album":       al,
		"Items":       items,
		"Page":        page,
		"Per":         per,
		"Total":       total,
		"HasNext":     hasNext,
		"HasPrev":     hasPrev,
		"NextURL":     s.joinBase(nextURL),
		"PrevURL":     s.joinBase(prevURL),
		"AuthEnabled": s.authEnabled,
	}); err != nil {
		if s.log != nil {
			s.log.Errorf("render album.html: %v", err)
		}
		http.Error(w, "template error", 500)
	}
}

// handleLogin rendert Login (GET) oder verarbeitet Anmeldeversuche (POST)
// inkl. CSRF-Validierung und Rate-Limit/Backoff.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		csrf := s.issueCSRF(w, r)
		s.render(w, r, "login.html", map[string]any{
			"Title":     "Anmelden",
			"SiteTitle": s.cfg.Server.Title,
			"Next":      safeRedirectTarget(r.URL.Query().Get("next")),
			"CSRF":      csrf,
		})
		return

	case http.MethodPost:
		// Login-Body klein halten (DoS-Schutz gegen übergroße Formulare).
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		// CSRF prüfen
		if !s.verifyCSRF(r, r.Form.Get("csrf")) {
			metrics.RecordLogin("csrf")
			s.render(w, r, "login.html", map[string]any{
				"Title":     "Anmelden",
				"SiteTitle": s.cfg.Server.Title,
				"Next":      r.Form.Get("next"),
				"Error":     "Ungültiges Formular. Bitte erneut versuchen.",
				"CSRF":      s.issueCSRF(w, r),
			})
			return
		}

		username := strings.TrimSpace(r.Form.Get("username"))
		password := r.Form.Get("password")
		next := safeRedirectTarget(r.Form.Get("next"))
		if username == "" || password == "" {
			metrics.RecordLogin("invalid")
			s.render(w, r, "login.html", map[string]any{
				"Title":     "Anmelden",
				"SiteTitle": s.cfg.Server.Title,
				"Next":      next,
				"Error":     "Bitte Nutzername und Passwort angeben.",
				"CSRF":      s.issueCSRF(w, r),
			})
			return
		}

		// Rate-Limit / Backoff nach Fehlschlägen
		ip := s.clientIP(r)
		if wait := s.lim.Check(ip, username); wait > 0 {
			metrics.RecordLogin("ratelimit")
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
			s.render(w, r, "login.html", map[string]any{
				"Title":     "Anmelden",
				"SiteTitle": s.cfg.Server.Title,
				"Next":      next,
				"Error":     fmt.Sprintf("Zu viele Versuche. Bitte in %d Sekunden erneut versuchen.", int(wait.Seconds())),
				"CSRF":      s.issueCSRF(w, r),
			})
			return
		}

		u, groups, err := s.auth.Authenticate(username, password)
		if err != nil {
			metrics.RecordLogin("error")

			s.log.Warnf(`login: auth error for user=%q: %v`, username, err)

			s.lim.Fail(ip, username)
			s.render(w, r, "login.html", map[string]any{
				"Title":     "Anmelden",
				"SiteTitle": s.cfg.Server.Title,
				"Next":      next,
				"Error":     "Anmeldung fehlgeschlagen.",
				"CSRF":      s.issueCSRF(w, r),
			})
			return
		}
		if u == "" {
			metrics.RecordLogin("invalid")
			s.render(w, r, "login.html", map[string]any{
				"Title":     "Anmelden",
				"SiteTitle": s.cfg.Server.Title,
				"Next":      next,
				"Error":     "Anmeldung fehlgeschlagen.",
				"CSRF":      s.issueCSRF(w, r),
			})
			return
		}

		metrics.RecordLogin("ok")
		s.lim.Reset(ip, username)

		s.sess.Set(w, r, Session{User: u, Groups: groups})
		if next == "" {
			next = "/"
		}
		s.redirect(w, r, next, http.StatusSeeOther)
		return
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// handleLogout beendet die Session und leitet zur Startseite.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.sess.Clear(w, r)
	s.redirect(w, r, "/", http.StatusSeeOther)
}

// handleThumbs liefert Thumbnails aus dem zentralen Cache, erzeugt bei Bedarf.
func (s *Server) handleThumbs(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/thumbs/")
	if !s.authorizeAlbumFile(w, r, rel) {
		return
	}
	rel = s.mapKeyToDir(rel)

	full, ok := safeJoin(s.cfg.Server.Root, rel)
	if !ok {
		if s.log != nil {
			s.log.Errorf(`thumb serve denied rel=%q`, rel)
		}
		http.NotFound(w, r)
		return
	}
	ww := &rwc{ResponseWriter: w}
	if err := s.thumbs.Serve(ww, r, full); err != nil {
		if s.log != nil {
			s.log.Errorf(`thumb serve error src=%q err=%v`, full, err)
		}
		return
	}
	if s.log != nil {
		// 304 (bedingter Request) ist ein normaler Erfolgsfall, kein Fehler.
		if ww.status == http.StatusOK || ww.status == http.StatusNotModified {
			s.log.Infof(`thumb served src=%q status=%d`, full, ww.status)
		} else {
			s.log.Errorf(`thumb not served src=%q status=%d`, full, ww.status)
		}
	}
}

// handleFiles liefert Originaldateien mit korrekt gesetztem MIME-Type.
func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/files/")
	if !s.authorizeAlbumFile(w, r, rel) {
		return
	}
	rel = s.mapKeyToDir(rel)

	full, ok := safeJoin(s.cfg.Server.Root, rel)
	if !ok {
		if s.log != nil {
			s.log.Errorf(`file serve denied rel=%q`, rel)
		}
		http.NotFound(w, r)
		return
	}
	ww := &rwc{ResponseWriter: w}
	serveFile(ww, r, full, "")
	if s.log != nil {
		// 304 (bedingter Request) ist ein normaler Erfolgsfall, kein Fehler.
		if ww.status == http.StatusOK || ww.status == http.StatusNotModified {
			s.log.Infof(`file served path=%q status=%d`, full, ww.status)
		} else {
			s.log.Errorf(`file not served path=%q status=%d`, full, ww.status)
		}
	}
}

// authorizeAlbumFile setzt die Album-Zugriffskontrolle für /files/ und /thumbs/
// durch. Der erste Pfad-Segment-Key adressiert das Album; existiert es nicht
// oder darf der Anfragende es nicht sehen, wird 404 gesendet (Existenz privater
// Alben wird nicht preisgegeben) und false zurückgegeben.
//
// Ohne diese Prüfung wären Originaldateien/Thumbnails privater Alben anonym
// direkt abrufbar (die canAccess-Prüfung greift sonst nur auf den HTML-Seiten).
func (s *Server) authorizeAlbumFile(w http.ResponseWriter, r *http.Request, rel string) bool {
	key := firstSegment(rel)
	al, ok := s.alb.Get(key)
	if !ok {
		if s.log != nil && s.log.Enabled(logx.Debug) {
			s.log.Debugf(`file access denied: unknown album key=%q`, key)
		}
		http.NotFound(w, r)
		return false
	}
	user, groups := s.sess.CurrentUser(r)
	if !canAccess(user, groups, al) {
		if s.log != nil {
			s.log.Warnf(`file access denied user=%q key=%q public=%v require_login=%v`, user, key, al.Public, al.RequireLogin)
		}
		http.NotFound(w, r)
		return false
	}
	return true
}

// mapKeyToDir wandelt URLs der Form "KEY/rest" in "DIR/rest" um.
// Falls KEY unbekannt ist, bleibt rel unverändert.
func (s *Server) mapKeyToDir(rel string) string {
	key := firstSegment(rel)
	if key == "" {
		return rel
	}
	for _, a := range s.cfg.Albums {
		if a.Key == key {
			rest := strings.TrimPrefix(rel, key)
			rest = strings.TrimPrefix(rest, "/")
			if a.Dir == "" || a.Dir == "." {
				return rest
			}
			return a.Dir + "/" + rest
		}
	}
	// Debug-Log, wenn kein Mapping existiert
	if s.log != nil && s.log.Enabled(logx.Debug) {
		s.log.Debugf(`mapKeyToDir: unknown key=%q rel=%q -> unchanged`, key, rel)
	}
	return rel
}

// debugAlbums gibt die aufgelösten Alben samt Pfaden aus (Debug-Hilfe).
func (s *Server) debugAlbums(w http.ResponseWriter, r *http.Request) {
	for _, al := range s.alb.All() {
		fmt.Fprintf(w, "key=%s name=%q dir=%q abs=%q href=/album/%s public=%v\n",
			al.Key, al.Name, al.Dir, filepath.Join(s.cfg.Server.Root, al.Dir), al.Key, al.Public)
	}
}

// debugRender rendert ein Template namentlich (z.B. /debug/render/index.html).
func (s *Server) debugRender(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/debug/render/")
	data := map[string]any{
		"Title":     "Debug",
		"SiteTitle": s.cfg.Server.Title,
	}
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		if s.log != nil {
			s.log.Errorf("debug render %q: %v", name, err)
		}
		http.Error(w, "template error", 500)
	}
}

// rwc kapselt den ResponseWriter inkl. Statuscode.
type rwc struct {
	http.ResponseWriter
	status int
}

func (w *rwc) WriteHeader(s int) { w.status = s; w.ResponseWriter.WriteHeader(s) }

func (w *rwc) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// atoiDefault parst eine Ganzzahl, liefert bei Fehler den Defaultwert.
func atoiDefault(s string, d int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return d
	}
	return n
}

// urlQueryEscape ersetzt minimal Leerzeichen für „next“-Parameter.
func urlQueryEscape(s string) string {
	repl := strings.NewReplacer(" ", "%20")
	return repl.Replace(s)
}

// render führt ein benanntes Template mit Standardfeldern aus.
func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data map[string]any) {
	if _, ok := data["Title"]; !ok {
		data["Title"] = s.cfg.Server.Title
	}
	if _, ok := data["SiteTitle"]; !ok {
		data["SiteTitle"] = s.cfg.Server.Title
	}
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		if s.log != nil {
			s.log.Errorf("render %s: %v", name, err)
		}
		http.Error(w, "template error", http.StatusInternalServerError)
	}
}

// canAccess entscheidet, ob ein Nutzer ein Album ÖFFNEN und dessen Bilder sehen
// darf.
//
// Wichtig: al.Public steuert NUR die Sichtbarkeit in der Übersicht (siehe
// canList), NICHT den Zugriff. Sobald require_login, allow_users oder
// require_groups gesetzt sind, ist ein passender Login erforderlich – auch bei
// public: true. So kann ein Album in der Übersicht erscheinen, sich aber erst
// nach Login öffnen lassen.
func canAccess(user string, groups []string, al config.Album) bool {
	restricted := al.RequireLogin || len(al.AllowUsers) > 0 || len(al.RequireGroups) > 0
	if !restricted {
		// keine Beschränkung: öffentliche Alben sind frei zugänglich,
		// nicht-öffentliche ohne jede Regel bleiben gesperrt.
		return al.Public
	}
	// Ab hier gilt eine Zugriffsbeschränkung → Login nötig.
	if user == "" {
		return false
	}
	// Whitelist hat Vorrang: ist sie gesetzt, nur explizit erlaubte Nutzer.
	if len(al.AllowUsers) > 0 {
		return contains(al.AllowUsers, user)
	}
	// Gruppenanforderung: ist sie gesetzt, muss Schnittmenge bestehen.
	if len(al.RequireGroups) > 0 {
		return intersects(groups, al.RequireGroups)
	}
	// sonst nur Login notwendig.
	return true
}

// canList entscheidet, ob ein Album in der Übersicht erscheint. Öffentliche
// Alben werden immer gelistet (auch wenn der Zugriff einen Login erfordert),
// private Alben nur, wenn der Nutzer sie ohnehin öffnen darf.
func canList(user string, groups []string, al config.Album) bool {
	if al.Public {
		return true
	}
	return canAccess(user, groups, al)
}

// contains testet Mitgliedschaft in einer Slice.
func contains(xs []string, s string) bool {
	for _, v := range xs {
		if v == s {
			return true
		}
	}
	return false
}

// intersects prüft Schnittmenge zweier String-Slices.
func intersects(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(a))
	for _, x := range a {
		set[x] = struct{}{}
	}
	for _, y := range b {
		if _, ok := set[y]; ok {
			return true
		}
	}
	return false
}

// ---- Rate Limiter ----

// rateLimiter zählt Fehlschläge pro (IP|user) und erzwingt exponentielles Backoff.
type rateLimiter struct {
	window      time.Duration
	maxFails    int
	baseBackoff time.Duration
	maxBackoff  time.Duration

	mu  sync.Mutex
	tab map[string]*rlState
}

type rlState struct {
	first time.Time
	fails int
}

func (l *rateLimiter) key(ip, user string) string {
	if user == "" {
		user = "-"
	}
	return ip + "|" + strings.ToLower(user)
}

// Check liefert Wartezeit, falls die Fail-Schwelle überschritten wurde.
func (l *rateLimiter) Check(ip, user string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tab == nil {
		l.tab = make(map[string]*rlState)
	}
	k := l.key(ip, user)
	st, ok := l.tab[k]
	if !ok {
		return 0
	}
	// Fenster abgelaufen → reset
	if st.first.IsZero() || time.Since(st.first) > l.window {
		delete(l.tab, k)
		return 0
	}
	if st.fails <= l.maxFails {
		return 0
	}
	over := st.fails - l.maxFails
	wait := l.baseBackoff << uint(over-1)
	if wait > l.maxBackoff {
		wait = l.maxBackoff
	}
	return wait
}

// Fail erhöht den Zähler und gibt ggf. aktuelle Backoff-Dauer zurück.
func (l *rateLimiter) Fail(ip, user string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tab == nil {
		l.tab = make(map[string]*rlState)
	}
	k := l.key(ip, user)
	st, ok := l.tab[k]
	if !ok {
		st = &rlState{first: time.Now()}
		l.tab[k] = st
	}
	st.fails++
	if st.fails <= l.maxFails {
		return 0
	}
	over := st.fails - l.maxFails
	wait := l.baseBackoff << uint(over-1)
	if wait > l.maxBackoff {
		wait = l.maxBackoff
	}
	return wait
}

// Reset entfernt den Fail-Status für (ip|user), z.B. nach erfolgreichem Login.
func (l *rateLimiter) Reset(ip, user string) {
	l.mu.Lock()
	if l.tab != nil {
		delete(l.tab, l.key(ip, user))
	}
	l.mu.Unlock()
}

// clientIP extrahiert die Client-IP. X-Forwarded-For wird NUR ausgewertet, wenn
// server.trust_proxy_headers gesetzt ist. Andernfalls ist der Header beliebig
// fälschbar und würde das Login-Rate-Limit aushebeln (jeder Fake-Wert = eigener
// Bucket). Ohne Trust wird die echte RemoteAddr verwendet.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.Server.TrustProxyHeaders {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			if i := strings.IndexByte(xff, ','); i >= 0 {
				return strings.TrimSpace(xff[:i])
			}
			return strings.TrimSpace(xff)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// safeRedirectTarget lässt nur lokale Pfade als Redirect-Ziel zu und verhindert
// Open-Redirects: leere/relative Werte, protokoll-relative URLs ("//host"),
// den Backslash-Trick ("/\\host") sowie Header-Injection werden zu "/".
func safeRedirectTarget(next string) string {
	if next == "" || next[0] != '/' {
		return "/"
	}
	if len(next) > 1 && (next[1] == '/' || next[1] == '\\') {
		return "/"
	}
	if strings.ContainsAny(next, "\r\n") {
		return "/"
	}
	return next
}
