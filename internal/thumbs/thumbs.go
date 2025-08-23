package thumbs

import (
	"crypto/sha256"
	"encoding/hex"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"golang.org/x/image/draw"

	"example.com/gallery/internal/logx"
)

type Service struct {
	root  string
	cache string
	maxW  int
	maxH  int

	mu     sync.Mutex
	builds map[string]*build // key: abs src path

	log *logx.Logger
}

type build struct {
	wg  sync.WaitGroup
	err error
}

func New(root string, maxW, maxH int) *Service {
	cache := filepath.Join(root, ".thumbs")
	_ = os.MkdirAll(cache, 0o755)
	return &Service{
		root:   root,
		cache:  cache,
		maxW:   maxW,
		maxH:   maxH,
		builds: make(map[string]*build),
		log:    logx.Module("thumbs"),
	}
}

func (s *Service) Serve(w http.ResponseWriter, r *http.Request, srcAbs string) error {
	// Zugriff nur innerhalb des Roots erlauben
	if !strings.HasPrefix(srcAbs, s.root) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil
	}
	thumb := s.thumbPath(srcAbs)

	// Cache-Hit?
	if fi, err := os.Stat(thumb); err == nil && fi.Mode().IsRegular() {
		if s.log.Enabled(logx.Debug) {
			s.log.Debugf("cache hit src=%q thumb=%q", srcAbs, thumb)
		}
		s.serveFile(w, r, thumb, fi)
		return nil
	}

	// Singleflight: parallele Thumb-Anfragen bauen nur einmal
	b := s.getOrCreateBuild(srcAbs)
	start := time.Now()
	b.wg.Wait()
	if b.err != nil {
		s.log.Warnf("build error src=%q err=%v", srcAbs, b.err)
		http.Error(w, "thumb error", http.StatusInternalServerError)
		return b.err
	}
	if s.log.Enabled(logx.Debug) {
		s.log.Debugf("built src=%q dur=%s", srcAbs, time.Since(start))
	}

	// Senden
	if fi, err := os.Stat(thumb); err == nil {
		s.serveFile(w, r, thumb, fi)
		return nil
	}
	http.NotFound(w, r)
	return nil
}

// getOrCreateBuild startet ggf. den Build in einem eigenen Goroutine.
func (s *Service) getOrCreateBuild(srcAbs string) *build {
	s.mu.Lock()
	if b, ok := s.builds[srcAbs]; ok {
		s.mu.Unlock()
		return b
	}
	b := &build{}
	b.wg.Add(1)
	s.builds[srcAbs] = b
	s.mu.Unlock()

	go func() {
		defer b.wg.Done()
		if s.log.Enabled(logx.Debug) {
			s.log.Debugf("build start src=%q", srcAbs)
		}
		b.err = s.build(srcAbs)
		// Cleanup Eintrag, damit spätere Änderungen neu gebaut werden können
		s.mu.Lock()
		delete(s.builds, srcAbs)
		s.mu.Unlock()
		if s.log.Enabled(logx.Debug) {
			s.log.Debugf("build end   src=%q err=%v", srcAbs, b.err)
		}
	}()

	return b
}

func (s *Service) thumbPath(srcAbs string) string {
	h := sha256.Sum256([]byte(srcAbs))
	name := hex.EncodeToString(h[:]) + ".jpg"
	return filepath.Join(s.cache, name)
}

func (s *Service) serveFile(w http.ResponseWriter, r *http.Request, path string, fi os.FileInfo) {
	// schwaches ETag: Größe + mtime ns
	etag := `W/"` + hex.EncodeToString(sha256.New().Sum([]byte(fi.ModTime().UTC().Format(time.RFC3339Nano)+":"+strconvFormatInt(fi.Size())))) + `"`

	// Conditional GET
	if inm := r.Header.Get("If-None-Match"); inm != "" && strings.Contains(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if ims := r.Header.Get("If-Modified-Since"); ims != "" {
		if t, err := http.ParseTime(ims); err == nil && fi.ModTime().Before(t.Add(1*time.Second)) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	// Caching-Header
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=604800, immutable") // 7 Tage
	w.Header().Set("ETag", etag)
	w.Header().Set("Last-Modified", fi.ModTime().UTC().Format(http.TimeFormat))

	http.ServeContent(w, r, filepath.Base(path), fi.ModTime(), f)
}

func (s *Service) build(srcAbs string) error {
	// Quelle öffnen
	in, err := os.Open(srcAbs)
	if err != nil {
		return err
	}
	defer in.Close()

	// dekodieren
	img, _, err := image.Decode(in)
	if err != nil {
		return err
	}

	// Zielgröße berechnen
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	nw, nh := fit(w, h, s.maxW, s.maxH)

	// skalieren
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Over, nil)

	// schreiben (atomar)
	outPath := s.thumbPath(srcAbs)
	tmp := outPath + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = jpeg.Encode(out, dst, &jpeg.Options{Quality: 82})
	cerr := out.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, outPath)
}

func fit(w, h, mw, mh int) (int, int) {
	rw := float64(mw) / float64(w)
	rh := float64(mh) / float64(h)
	r := rw
	if rh < rw {
		r = rh
	}
	if r > 1 {
		r = 1
	}
	return int(float64(w)*r + 0.5), int(float64(h)*r + 0.5)
}

// --- kleine Helfer ---

func strconvFormatInt(n int64) string {
	// vermeidet zusätzliche strconv-Importe
	return string(appendInt(nil, n))
}

func appendInt(dst []byte, n int64) []byte {
	neg := n < 0
	if neg {
		n = -n
	}
	// max 19 Dezimalstellen für int64
	var buf [20]byte
	i := len(buf)
	for {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
		if n == 0 {
			break
		}
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return append(dst, buf[i:]...)
}
