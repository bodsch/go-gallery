package web

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	// "log"
	"mime"
	"net/http"
	// "os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"example.com/gallery/internal/albums"
	"example.com/gallery/internal/config"
	"example.com/gallery/internal/logx"
	"example.com/gallery/internal/thumbs"
)

//go:embed templates/* static/*
var uiFS embed.FS

type Authenticator interface {
	Authenticate(username, password string) (user string, groups []string, err error)
}

type NoAuth struct{}

func (NoAuth) Authenticate(username, password string) (string, []string, error) {
	return "", nil, ErrAuthDisabled
}

type Server struct {
	cfg         config.Config
	auth        Authenticator
	alb         albums.Repo
	thb         *thumbs.Service
	tpl         *template.Template
	sess        *SessionManager
	mux         *http.ServeMux
	authEnabled bool
	logDebug    bool
	log         *logx.Logger
}

func NewServer(cfg config.Config, auth Authenticator, albumRepo albums.Repo, thumbsSvc *thumbs.Service) http.Handler {

	tpl := template.Must(template.New("root").ParseFS(
		uiFS,
		"templates/layout.html",
		"templates/index.html",
		"templates/album.html",
		"templates/album_items.html",
		"templates/login.html",
	))
	sess := NewSessionManager(cfg.Server.Secret, cfg.Server.CookieName)

	s := &Server{
		cfg:         cfg,
		auth:        auth,
		alb:         albumRepo,
		thb:         thumbsSvc,
		tpl:         tpl,
		sess:        sess,
		mux:         http.NewServeMux(),
		authEnabled: !isNoAuth(auth),
		// logDebug:    strings.EqualFold(cfg.Server.LogLevel, "debug"),
		log: logx.Module("server"),
	}

	staticFS, _ := fs.Sub(uiFS, "static")
	s.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))

	s.mux.HandleFunc("/", s.handleIndex)
	s.mux.HandleFunc("/album/", s.handleAlbum)
	s.mux.HandleFunc("/files/", s.handleFiles)
	s.mux.HandleFunc("/thumbs/", s.handleThumbs)
	s.mux.HandleFunc("/login", s.handleLogin)
	s.mux.HandleFunc("/logout", s.handleLogout)

	_ = mime.AddExtensionType(".webp", "image/webp")

	if s.logDebug {
		for _, tt := range s.tpl.Templates() {
			s.log.Debugf("tpl: %s", tt.Name())
		}
		s.mux.HandleFunc("/debug/templates", func(w http.ResponseWriter, r *http.Request) {
			var names []string
			for _, tt := range s.tpl.Templates() {
				names = append(names, tt.Name())
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte(strings.Join(names, "\n")))
		})
		s.mux.HandleFunc("/debug/albums", s.handleDebugAlbums)
	}

	s.mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })

	return s.logmw(s.mux)
}

func isNoAuth(a Authenticator) bool { _, ok := a.(NoAuth); return ok }

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	user, groups := s.sess.CurrentUser(r)

	type albumVM struct {
		Key    string
		Name   string
		Public bool
		Locked bool
	}
	var vms []albumVM
	for _, al := range s.alb.All() {
		locked := !albums.CanSee(user, groups, al)
		vms = append(vms, albumVM{Key: al.Key, Name: al.Name, Public: al.Public, Locked: locked})
	}
	sort.Slice(vms, func(i, j int) bool { return strings.ToLower(vms[i].Name) < strings.ToLower(vms[j].Name) })
	if s.logDebug {
		keys := make([]string, 0, len(vms))
		for _, vm := range vms {
			keys = append(keys, vm.Key)
		}
		s.log.Debugf("index(list-all): albums=%v", keys)
	}
	data := map[string]any{
		"Title":       "Albums",
		"SiteTitle":   s.cfg.Server.Title,
		"User":        user,
		"Albums":      vms,
		"AuthEnabled": s.authEnabled,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tpl.ExecuteTemplate(w, "index.html", data); err != nil {
		s.log.Errorf("render index.html: %v", err)
		http.Error(w, "template error", 500)
	}
}

func (s *Server) handleAlbum(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/album/")
	key := firstSegment(rest)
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

	// Pagination: Default aus Config, Override via ?per=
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

	s.log.Debugf("album: key=%s dir=%q total=%d page=%d per=%d slice=[%d:%d] hasNext=%v",
		al.Key, root, total, page, per, start, end, hasNext)

	// Fragment (nur Items) + nächste URL als Header für Lazy-Loading
	if r.URL.Query().Get("fragment") == "1" {
		if hasNext {
			w.Header().Set("Link", fmt.Sprintf("<%s>; rel=\"next\"", nextURL))
			w.Header().Set("X-Next-URL", nextURL)
		} else {
			w.Header().Del("Link")
			w.Header().Set("X-Next-URL", "")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		data := map[string]any{"Album": al, "Items": items}
		if err := s.tpl.ExecuteTemplate(w, "album_items.html", data); err != nil {
			s.log.Errorf("render album_items.html: %v", err)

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
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tpl.ExecuteTemplate(w, "album.html", data); err != nil {
		s.log.Errorf("render album.html: %v", err)

		http.Error(w, "template error", 500)
	}
}

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/files/")
	key := firstSegment(rest)
	rel := strings.TrimPrefix(rest, key+"/")
	al, ok := s.alb.Get(key)
	if !ok {
		http.NotFound(w, r)
		return
	}
	user, groups := s.sess.CurrentUser(r)
	if !albums.CanSee(user, groups, al) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	root := filepath.Join(s.cfg.Server.Root, al.Dir)
	path, ok := safeJoin(root, rel)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	serveFile(w, r, path, ct)
}

func (s *Server) handleThumbs(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/thumbs/")
	key := firstSegment(rest)
	rel := strings.TrimPrefix(rest, key+"/")
	al, ok := s.alb.Get(key)
	if !ok {
		http.NotFound(w, r)
		return
	}
	user, groups := s.sess.CurrentUser(r)
	if !albums.CanSee(user, groups, al) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	root := filepath.Join(s.cfg.Server.Root, al.Dir)
	src, ok := safeJoin(root, rel)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.log.Debugf("thumb: key=%s rel=%q src=%q", al.Key, rel, src)

	s.thb.Serve(w, r, src)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	/* */
	switch r.Method {
	case "GET":
		user, _ := s.sess.CurrentUser(r)
		data := map[string]any{
			"Title":       "Login",
			"SiteTitle":   s.cfg.Server.Title,
			"User":        user,
			"Error":       "",
			"AuthEnabled": s.authEnabled,
			"Next":        r.URL.Query().Get("next"),
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")

		if err := s.tpl.ExecuteTemplate(w, "login.html", data); err != nil {
			s.log.Errorf("render login.html: %v", err)

			http.Error(w, "template error", 500)
		}

	case "POST":
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", 400)
			return
		}
		u := strings.TrimSpace(r.Form.Get("username"))
		p := r.Form.Get("password")
		next := r.Form.Get("next")
		user, groups, err := s.auth.Authenticate(u, p)

		if err != nil {
			s.log.Errorf("login: auth error for user=%q: %v", u, err)
		}

		if err != nil || user == "" {
			data := map[string]any{
				"Title":       "Login",
				"SiteTitle":   s.cfg.Server.Title,
				"User":        "",
				"Error":       "Ungültige Anmeldedaten",
				"AuthEnabled": s.authEnabled,
				"Next":        next,
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")

			if err := s.tpl.ExecuteTemplate(w, "login.html", data); err != nil {
				s.log.Errorf("render login.html: %v", err)

				http.Error(w, "template error", 500)
			}
			// _ = s.tpl.ExecuteTemplate(w, "login.html", data)
			return
		}
		s.sess.Set(w, r, Session{User: user, Groups: groups, Exp: time.Now().Add(24 * time.Hour).Unix()})
		if next != "" {
			http.Redirect(w, r, next, http.StatusSeeOther)
		} else {
			http.Redirect(w, r, "/", http.StatusSeeOther)
		}
	default:
		http.Error(w, "method not allowed", 405)
	}
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.sess.Clear(w, r)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// --- debug helpers ---

func (s *Server) handleDebugAlbums(w http.ResponseWriter, r *http.Request) {
	user, groups := s.sess.CurrentUser(r)
	type row struct {
		Key, Name, Dir, Href, Abs string
		Public                    bool
		Count                     int
	}
	var rows []row
	for _, al := range s.alb.All() {
		if !albums.CanSee(user, groups, al) && !al.Public {
			// trotzdem auflisten
		}
		root := filepath.Join(s.cfg.Server.Root, al.Dir)
		items := listImages(root)
		rows = append(rows, row{
			Key: al.Key, Name: al.Name, Dir: al.Dir, Href: "/album/" + al.Key,
			Abs: root, Public: al.Public, Count: len(items),
		})
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	for _, r := range rows {
		_, _ = w.Write([]byte(
			fmt.Sprintf("key=%s name=%q dir=%q abs=%q href=%s public=%v count=%d\n",
				r.Key, r.Name, r.Dir, r.Abs, r.Href, r.Public, r.Count)))
	}
}

// --- logging middleware ---

type rwc struct {
	http.ResponseWriter
	status int
	size   int
}

func (w *rwc) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }
func (w *rwc) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.size += n
	return n, err
}

func (s *Server) logmw(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := &rwc{ResponseWriter: w, status: 200}
		user, _ := s.sess.CurrentUser(r)
		next.ServeHTTP(ww, r)
		ua := r.Header.Get("User-Agent")
		ref := r.Header.Get("Referer")
		ip := r.Header.Get("X-Forwarded-For")
		if ip == "" {
			ip = r.RemoteAddr
		}
		s.log.Infof(`ip=%q method=%s path=%q status=%d bytes=%d dur=%s user=%q ua=%q ref=%q`,
			ip, r.Method, r.URL.RequestURI(), ww.status, ww.size, time.Since(start), user, ua, ref)
	})
}

// --- small utils ---

func atoiDefault(s string, def int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

func urlQueryEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case ' ':
			b.WriteString("%20")
		case '?':
			b.WriteString("%3F")
		case '&':
			b.WriteString("%26")
		case '=':
			b.WriteString("%3D")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

/*
func (s *Server) logf(format string, args ...any) {
	// Hier einheitliches Format erzwingen
	ts := time.Now().Format("2006-01-02 15:04:05")
	line := fmt.Sprintf(format, args...)
	s.logger.Printf("[%s] %s", ts, line)
}
*/
