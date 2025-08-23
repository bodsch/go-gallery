package web

import (
	"fmt"
	"html/template"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"example.com/gallery/internal/albums"
	"example.com/gallery/internal/config"
	"example.com/gallery/internal/logx"
	"example.com/gallery/internal/metrics"
	"example.com/gallery/internal/thumbs"
)

// Auth
type Authenticator interface {
	Authenticate(username, password string) (string, []string, error)
}
type NoAuth struct{}

func (NoAuth) Authenticate(username, password string) (string, []string, error) {
	return "", nil, fmt.Errorf("auth disabled")
}

// nur die Methoden, die wir wirklich nutzen
type albumStore interface {
	All() []albums.Album
	Get(key string) (albums.Album, bool)
}

// singleton für Reload
var instance *Server

type Server struct {
	cfg         config.Config
	alb         albumStore
	sess        *SessionManager
	auth        Authenticator
	authEnabled bool
	tpl         *template.Template
	log         *logx.Logger

	thumbs *thumbs.Service
	mux    *http.ServeMux
}

func NewServer(cfg config.Config, auth Authenticator, repo albumStore, thumbSvc *thumbs.Service) http.Handler {
	sess := NewSessionManager(cfg.Server.Secret, cfg.Server.CookieName)
	// Session-Optionen aus Config anwenden
	opts := SessionOptions{
		MaxAge:      cfg.SessionMaxAge(),
		IdleTimeout: cfg.SessionIdle(),
		RenewBefore: cfg.SessionRenew(),
		RollingIdle: cfg.SessionRolling(),
	}
	// 0-Werte bedeuten: Manager-Defaults beibehalten
	if opts.MaxAge > 0 || opts.IdleTimeout > 0 || opts.RenewBefore > 0 || !opts.RollingIdle {
		// RollingIdle default ist true; wenn false konfiguriert → setzen
		if opts.MaxAge == 0 {
			opts.MaxAge = 24 * 60 * 60 * 1e9 // fallback 24h
		}
		if opts.IdleTimeout == 0 {
			opts.IdleTimeout = 30 * 60 * 1e9 // fallback 30m
		}
		if opts.RenewBefore == 0 {
			opts.RenewBefore = 5 * 60 * 1e9 // fallback 5m
		}
		sess.SetOptions(opts)
	}

	s := &Server{
		cfg:         cfg,
		alb:         repo,
		sess:        sess,
		auth:        auth,
		authEnabled: !(auth == nil || auth == (NoAuth{})),
		log:         logx.Module("web"),
		thumbs:      thumbSvc,
		mux:         http.NewServeMux(),
	}

	// Templates
	tpl := template.New("root")
	tpl.Funcs(template.FuncMap{
		"safe": func(s string) template.HTML { return template.HTML(s) },
	})
	t, err := tpl.ParseGlob(filepath.Join("internal/web/templates/*.html"))
	if err != nil {
		panic(err)
	}
	s.tpl = t

	// Routen
	s.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("internal/web/static"))))
	s.mux.HandleFunc("/", s.handleIndex)
	s.mux.HandleFunc("/album/", s.handleAlbum)
	s.mux.HandleFunc("/login", s.handleLogin)
	s.mux.HandleFunc("/logout", s.handleLogout)
	s.mux.HandleFunc("/thumbs/", s.handleThumbs)
	s.mux.HandleFunc("/files/", s.handleFiles)

	// Debug
	s.mux.HandleFunc("/debug/albums", s.debugAlbums)
	s.mux.HandleFunc("/debug/render/", s.debugRender)

	instance = s

	// Middleware: Session ggf. refreshen vor dynamischen Routen
	refreshMw := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/static/"),
			p == "/metrics",
			p == "/favicon.ico",
			p == "/login":
			// kein Refresh
		default:
			s.sess.MaybeRefresh(w, r)
		}
		s.mux.ServeHTTP(w, r)
	})
	return refreshMw
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	user, groups := s.sess.CurrentUser(r)
	als := visibleAlbums(s.alb, user, groups, s.authEnabled)

	type albumView struct {
		Key           string
		Name          string
		Public        bool
		RequireLogin  bool
		RequireGroups []string
		Locked        bool
	}

	views := make([]albumView, 0, len(als))
	for _, al := range als {
		locked := (!al.Public) || al.RequireLogin || (len(al.RequireGroups) > 0)
		views = append(views, albumView{
			Key:           al.Key,
			Name:          al.Name,
			Public:        al.Public,
			RequireLogin:  al.RequireLogin,
			RequireGroups: al.RequireGroups,
			Locked:        locked,
		})
	}

	if s.log != nil && s.log.Enabled(logx.Debug) {
		keys := make([]string, 0, len(views))
		hrefs := make([]string, 0, len(views))
		for _, v := range views {
			keys = append(keys, v.Key)
			hrefs = append(hrefs, "/album/"+v.Key)
		}
		s.log.Debugf("index: visible_albums=%d keys=%v hrefs(sample)=%v", len(views), keys, hrefs)
	}
	metrics.SetVisibleAlbums(len(views))

	data := map[string]any{
		"Title":       s.cfg.Server.Title,
		"SiteTitle":   s.cfg.Server.Title,
		"User":        user,
		"Albums":      views, // wichtig: Views mit Locked
		"AuthEnabled": s.authEnabled,
	}
	if err := s.tpl.ExecuteTemplate(w, "index.html", data); err != nil {
		if s.log != nil {
			s.log.Errorf("render index: %v", err)
		}
		http.Error(w, "template error", http.StatusInternalServerError)
	}
}

func (s *Server) handleAlbum(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/album/")
	key := firstSegment(rest) // aus files.go vorhanden
	al, ok := s.alb.Get(key)
	if !ok {
		http.NotFound(w, r)
		return
	}

	user, groups := s.sess.CurrentUser(r)
	if !albums.CanSee(user, groups, al) {
		http.Redirect(w, r, "/login?next="+urlQueryEscape("/album/"+al.Key), http.StatusSeeOther)
		return
	}

	// Pagination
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

	nextURL := ""
	prevURL := ""
	if hasNext {
		nextURL = fmt.Sprintf("/album/%s?page=%d&per=%d", al.Key, page+1, per)
	}
	if hasPrev {
		prevURL = fmt.Sprintf("/album/%s?page=%d&per=%d", al.Key, page-1, per)
	}

	if s.log != nil && s.log.Enabled(logx.Debug) {
		s.log.Debugf("album: key=%s dir=%q total=%d page=%d per=%d slice=[%d:%d] hasNext=%v",
			al.Key, root, total, page, per, start, end, hasNext)
	}

	// Prewarm: fehlende Thumbs der aktuellen Seite asynchron bauen
	for _, it := range items {
		src := filepath.Join(root, it.RelPath)
		s.thumbs.Schedule(src)
	}

	// Fragment-Render
	if r.URL.Query().Get("fragment") == "1" {
		if hasNext {
			w.Header().Set("X-Next-URL", nextURL)
		} else {
			w.Header().Set("X-Next-URL", "")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		data := map[string]any{"Album": al, "Items": items}
		if err := s.tpl.ExecuteTemplate(w, "album_items.html", data); err != nil {
			if s.log != nil {
				s.log.Errorf("render album_items.html: %v", err)
			}
			http.Error(w, "template error", 500)
		}
		return
	}

	// Vollseite
	data := map[string]any{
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
		"NextURL":     nextURL,
		"PrevURL":     prevURL,
		"AuthEnabled": s.authEnabled,
	}
	if err := s.tpl.ExecuteTemplate(w, "album.html", data); err != nil {
		if s.log != nil {
			s.log.Errorf("render album.html: %v", err)
		}
		http.Error(w, "template error", 500)
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		data := map[string]any{
			"Title":       "Login",
			"SiteTitle":   s.cfg.Server.Title,
			"AuthEnabled": s.authEnabled,
		}
		if err := s.tpl.ExecuteTemplate(w, "login.html", data); err != nil {
			if s.log != nil {
				s.log.Errorf("render login: %v", err)
			}
			http.Error(w, "template error", 500)
		}
	case http.MethodPost:
		_ = r.ParseForm()
		user := r.FormValue("username")
		pass := r.FormValue("password")
		if u, g, err := s.auth.Authenticate(user, pass); err == nil {
			exp := time.Now().Add(24 * time.Hour).Unix()
			s.sess.Set(w, r, Session{User: u, Groups: g, Exp: exp})
			next := r.FormValue("next")
			if next == "" {
				next = "/"
			}
			http.Redirect(w, r, next, http.StatusSeeOther)
		} else {
			if s.log != nil {
				s.log.Warnf("login: auth error for user=%q: %v", user, err)
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		}
	}
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.sess.Clear(w, r)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleThumbs(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/thumbs/")
	full, ok := safeJoin(s.cfg.Server.Root, rel)
	if !ok {
		http.NotFound(w, r)
		return
	}
	_ = s.thumbs.Serve(w, r, full)
}

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/files/")
	full, ok := safeJoin(s.cfg.Server.Root, rel)
	if !ok {
		http.NotFound(w, r)
		return
	}
	serveFile(w, r, full, "")
}

func (s *Server) debugAlbums(w http.ResponseWriter, r *http.Request) {
	for _, al := range s.alb.All() {
		fmt.Fprintf(w, "key=%s name=%q dir=%q abs=%q href=/album/%s public=%v count=%d\n",
			al.Key, al.Name, al.Dir, filepath.Join(s.cfg.Server.Root, al.Dir), al.Key, al.Public, len(listImages(filepath.Join(s.cfg.Server.Root, al.Dir))))
	}
}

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

// Helpers

type rwc struct {
	http.ResponseWriter
	status int
}

func (w *rwc) WriteHeader(s int) { w.status = s; w.ResponseWriter.WriteHeader(s) }

func atoiDefault(s string, d int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return d
	}
	return n
}

func urlQueryEscape(s string) string {
	repl := strings.NewReplacer(" ", "%20")
	return repl.Replace(s)
}

// lokale Berechnung der sichtbaren Alben
func visibleAlbums(repo albumStore, user string, groups []string, authEnabled bool) []albums.Album {
	all := repo.All()
	out := make([]albums.Album, 0, len(all))
	for _, al := range all {
		if albums.CanSee(user, groups, al) {
			out = append(out, al)
		}
	}
	return out
}
