package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"example.com/gallery/internal/albums"
	"example.com/gallery/internal/config"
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
}

func NewServer(cfg config.Config, auth Authenticator, albumRepo albums.Repo, thumbsSvc *thumbs.Service) http.Handler {
	tpl := template.New("root")
	tpl = template.Must(tpl.ParseFS(uiFS,
		"templates/layout.html",
		"templates/index.html",
		"templates/album.html",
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
		logDebug:    strings.EqualFold(cfg.Server.LogLevel, "debug"),
	}

	// LDAP Debug aktivieren, wenn möglich
	/*
		if la, ok := auth.(*ldapauth.LDAPAuth); ok {
			la.SetDebug(s.logDebug)
		}
	*/
	// static aus Embedded-FS
	staticFS, _ := fs.Sub(uiFS, "static")
	s.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))

	// routes
	s.mux.HandleFunc("/", s.handleIndex)
	s.mux.HandleFunc("/album/", s.handleAlbum)
	s.mux.HandleFunc("/files/", s.handleFiles)
	s.mux.HandleFunc("/thumbs/", s.handleThumbs)
	s.mux.HandleFunc("/login", s.handleLogin)
	s.mux.HandleFunc("/logout", s.handleLogout)

	// nach s.mux.HandleFunc("/logout", s.handleLogout)
	s.mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	// Komfort: /public -> /album/public
	s.mux.HandleFunc("/public", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/album/public", http.StatusSeeOther)
	})
	// Debug: sichtbare Alben und Hrefs
	if s.logDebug {
		s.mux.HandleFunc("/debug/albums", s.handleDebugAlbums)
		s.mux.HandleFunc("/debug/templates", func(w http.ResponseWriter, r *http.Request) {
			var names []string
			for _, tt := range s.tpl.Templates() {
				names = append(names, tt.Name())
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte(strings.Join(names, "\n")))
		})
		s.mux.HandleFunc("/debug/render/index", s.debugRenderIndex)
		s.mux.HandleFunc("/debug/render/album", s.debugRenderAlbum) // ?key=<albumkey>
	}

	// zusätzlicher MIME hint (harmlos wenn schon registriert)
	_ = mime.AddExtensionType(".webp", "image/webp")

	// Debug: registrierte Templates loggen
	if s.logDebug {
		for _, tt := range s.tpl.Templates() {
			log.Printf("tpl: %s", tt.Name())
		}
	}

	return s.logmw(s.mux)
}

func isNoAuth(a Authenticator) bool {
	_, ok := a.(NoAuth)
	return ok
}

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
		Locked bool // nicht sichtbar ohne Login/Gruppe
	}
	var vms []albumVM

	for _, al := range s.alb.All() {
		locked := !albums.CanSee(user, groups, al)
		vms = append(vms, albumVM{
			Key: al.Key, Name: al.Name, Public: al.Public, Locked: locked,
		})
	}

	sort.Slice(vms, func(i, j int) bool { return strings.ToLower(vms[i].Name) < strings.ToLower(vms[j].Name) })

	if s.logDebug {
		keys := make([]string, 0, len(vms))
		for _, vm := range vms {
			keys = append(keys, vm.Key)
		}
		log.Printf("index(list-all): albums=%v", keys)
	}

	data := map[string]any{
		"Title":       "Alben",
		"SiteTitle":   s.cfg.Server.Title,
		"User":        user,
		"Albums":      vms,
		"AuthEnabled": s.authEnabled,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tpl.ExecuteTemplate(w, "index.html", data); err != nil {
		if s.logDebug {
			log.Printf("render index.html: %v", err)
		}
		http.Error(w, "template error", 500)
	}
}

func prefixHrefs(as []albums.Album, n int) []string {
	if len(as) < n {
		n = len(as)
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, "/album/"+as[i].Key)
	}
	return out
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
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	root := filepath.Join(s.cfg.Server.Root, al.Dir)
	items := listImages(root)
	if s.logDebug {
		log.Printf("album: key=%s dir=%q items=%d", al.Key, root, len(items))
		names := make([]string, 0, len(items))
		for i := 0; i < len(items) && i < 50; i++ { // begrenzen
			names = append(names, items[i].RelPath)
		}
		log.Printf("album: key=%s dir=%q items=%d first=%v", al.Key, root, len(items), names)
	}
	data := map[string]any{
		"Title":       al.Name,
		"SiteTitle":   s.cfg.Server.Title,
		"User":        user,
		"Album":       al,
		"Items":       items,
		"AuthEnabled": s.authEnabled,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tpl.ExecuteTemplate(w, "album.html", data); err != nil {
		if s.logDebug {
			log.Printf("render album.html: %v", err)
		}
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
	if s.logDebug {
		log.Printf("thumb: key=%s rel=%q src=%q", al.Key, rel, src)
	}
	s.thb.Serve(w, r, src)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	/*
	 *
	 */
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
		_ = s.tpl.ExecuteTemplate(w, "login.html", data)

	case "POST":
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", 400)
			return
		}
		u := strings.TrimSpace(r.Form.Get("username"))
		p := r.Form.Get("password")
		next := r.Form.Get("next")
		user, groups, err := s.auth.Authenticate(u, p)

		if s.logDebug && err != nil {
			log.Printf("login: auth error for user=%q: %v", u, err)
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
				if s.logDebug {
					log.Printf("render login.html: %v", err)
				}
				http.Error(w, "template error", 500)
			}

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

// --- debugging middleware with status/bytes ---

func (s *Server) handleDebugAlbums(w http.ResponseWriter, r *http.Request) {
	user, groups := s.sess.CurrentUser(r)
	type row struct {
		Key, Name, Dir, Href, Abs string
		Public                    bool
		Count                     int
	}
	var rows []row
	for _, al := range s.alb.All() {
		if !albums.CanSee(user, groups, al) {
			continue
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

// debugRenderIndex: zeigt das tatsächlich gerenderte HTML der Index-Seite
func (s *Server) debugRenderIndex(w http.ResponseWriter, r *http.Request) {
	user, groups := s.sess.CurrentUser(r)
	var visible []albums.Album
	for _, al := range s.alb.All() {
		if albums.CanSee(user, groups, al) {
			visible = append(visible, al)
		}
	}
	data := map[string]any{
		"Title": "Alben", "SiteTitle": s.cfg.Server.Title, "User": user,
		"Albums": visible, "AuthEnabled": s.authEnabled,
	}
	var buf bytes.Buffer
	if err := s.tpl.ExecuteTemplate(&buf, "index.html", data); err != nil {
		log.Printf("render index.html error: %v", err)
		http.Error(w, err.Error(), 500)
		return
	}
	log.Printf("debug: index.html bytes=%d", buf.Len())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

// debugRenderAlbum: rendert ein Album roh
func (s *Server) debugRenderAlbum(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if key == "" {
		http.Error(w, "key required", 400)
		return
	}
	al, ok := s.alb.Get(key)
	if !ok {
		http.Error(w, "album not found", 404)
		return
	}
	user, groups := s.sess.CurrentUser(r)
	if !albums.CanSee(user, groups, al) {
		http.Error(w, "forbidden", 403)
		return
	}
	root := filepath.Join(s.cfg.Server.Root, al.Dir)
	items := listImages(root)
	data := map[string]any{
		"Title": al.Name, "SiteTitle": s.cfg.Server.Title, "User": user,
		"Album": al, "Items": items, "AuthEnabled": s.authEnabled,
	}
	var buf bytes.Buffer
	if err := s.tpl.ExecuteTemplate(&buf, "album.html", data); err != nil {
		log.Printf("render album.html error: %v", err)
		http.Error(w, err.Error(), 500)
		return
	}
	log.Printf("debug: album.html key=%s bytes=%d items=%d", al.Key, buf.Len(), len(items))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

// --- logging middleware with status/bytes ---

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

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	// Bei deaktivierter Auth: auf Startseite leiten
	if !s.authEnabled {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	// Session löschen und zurück zur Startseite
	s.sess.Clear(w, r)
	http.Redirect(w, r, "/", http.StatusSeeOther)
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
		log.Printf(`ip=%q method=%s path=%q status=%d bytes=%d dur=%s user=%q ua=%q ref=%q`,
			ip, r.Method, r.URL.RequestURI(), ww.status, ww.size, time.Since(start), user, ua, ref)
	})
}
