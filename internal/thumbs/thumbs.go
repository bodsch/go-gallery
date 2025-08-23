package thumbs

import (
	"crypto/sha256"
	"encoding/hex"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"golang.org/x/image/draw"

	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Service struct {
	root  string
	cache string
	maxW  int
	maxH  int

	mu     sync.Mutex
	builds map[string]*build // key: abs src path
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
	}
}

func (s *Service) Serve(w http.ResponseWriter, r *http.Request, srcAbs string) {
	// prüfe, ob src innerhalb root liegt
	if !strings.HasPrefix(srcAbs, s.root) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	thumb := s.thumbPath(srcAbs)

	// vorhanden? direkt senden
	if fi, err := os.Stat(thumb); err == nil && fi.Mode().IsRegular() {
		s.serveFile(w, r, thumb)
		return
	}

	// Singleflight: parallele Anfragen bauen nur einmal
	b := s.getOrCreateBuild(srcAbs)
	b.wg.Wait()
	if b.err != nil {
		http.Error(w, "thumb error", http.StatusInternalServerError)
		return
	}

	s.serveFile(w, r, thumb)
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
		b.err = s.build(srcAbs)
		// Cleanup Eintrag, damit spätere Änderungen neu gebaut werden können
		s.mu.Lock()
		delete(s.builds, srcAbs)
		s.mu.Unlock()
	}()

	return b
}

func (s *Service) thumbPath(srcAbs string) string {
	h := sha256.Sum256([]byte(srcAbs))
	name := hex.EncodeToString(h[:]) + ".jpg"
	return filepath.Join(s.cache, name)
}

func (s *Service) serveFile(w http.ResponseWriter, r *http.Request, path string) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, filepath.Base(path), fileModTime(f), f)
}

func fileModTime(f *os.File) (mt time.Time) {
	fi, err := f.Stat()
	if err == nil {
		mt = fi.ModTime()
	}
	return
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

	// schreiben
	tmp := s.thumbPath(srcAbs) + ".tmp"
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
	return os.Rename(tmp, s.thumbPath(srcAbs))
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
