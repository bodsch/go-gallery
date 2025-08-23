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
	"example.com/gallery/internal/metrics"
)

type Service struct {
	root  string
	cache string
	maxW  int
	maxH  int
	jpgQ  int

	// Singleflight pro Quelle
	mu     sync.Mutex
	builds map[string]*build

	// Worker-Pool
	once      sync.Once
	workers   int
	queue     chan string
	activeMu  sync.Mutex
	activeSet map[string]struct{} // dedupliziert gequeue-te Quellen

	log *logx.Logger
}

type build struct {
	wg  sync.WaitGroup
	err error
}

// New erstellt den Service; startet Worker mit Default 8.
func New(root string, cacheDir string, maxW, maxH int) *Service {
	// Fallback: altes Verhalten .thumbs im Root
	cache := cacheDir
	if cache == "" {
		cache = filepath.Join(root, ".thumbs")
	}
	_ = os.MkdirAll(cache, 0o755)

	s := &Service{
		root:      filepath.Clean(root),
		cache:     filepath.Clean(cache),
		maxW:      maxW,
		maxH:      maxH,
		jpgQ:      82,
		builds:    make(map[string]*build),
		workers:   8,
		activeSet: make(map[string]struct{}),
		log:       logx.Module("thumbs"),
	}
	s.startWorkers()
	return s
}

// SetWorkers passt die Parallelität an.
func (s *Service) SetWorkers(n int) {
	if n < 1 {
		n = 1
	}
	s.workers = n
	// bewusst kein Live-Resize der Goroutinen; für Einfachheit nur beim Init nutzen
}

func (s *Service) startWorkers() {
	s.once.Do(func() {
		s.queue = make(chan string, 1024)
		for i := 0; i < s.workers; i++ {
			go s.worker()
		}
	})
}

func (s *Service) worker() {
	for src := range s.queue {
		b := s.ensureBuild(src)
		b.wg.Wait()
		s.activeMu.Lock()
		delete(s.activeSet, src)
		metrics.SetThumbsBuilding(len(s.activeSet))
		s.activeMu.Unlock()
	}
}

// Schedule reiht eine Quelle zum asynchronen Build ein.
func (s *Service) Schedule(srcAbs string) {
	// nur Quellen unterhalb des Root zulassen
	if !strings.HasPrefix(srcAbs, s.root+string(os.PathSeparator)) && srcAbs != s.root {
		if s.log.Enabled(logx.Debug) {
			s.log.Debugf(`skip schedule outside root src=%q root=%q`, srcAbs, s.root)
		}
		return
	}

	// bereits fertig?
	if fi, err := os.Stat(s.thumbPath(srcAbs)); err == nil && fi.Mode().IsRegular() {
		return
	}
	// schon in Arbeit?
	s.activeMu.Lock()
	if _, ok := s.activeSet[srcAbs]; ok {
		s.activeMu.Unlock()
		return
	}
	s.activeSet[srcAbs] = struct{}{}
	metrics.SetThumbsBuilding(len(s.activeSet))
	s.activeMu.Unlock()

	select {
	case s.queue <- srcAbs:
	default:
		// Queue voll → sofort singleflight-build starten
		if s.log.Enabled(logx.Debug) {
			s.log.Debugf("queue full, immediate build src=%q", srcAbs)
		}
		s.ensureBuild(srcAbs)
	}
}

// Serve liefert den Thumb; wenn er fehlt, baut singleflight und liefert danach aus.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, srcAbs string) error {
	if !strings.HasPrefix(srcAbs, s.root) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil
	}
	thumb := s.thumbPath(srcAbs)

	// Cache-Hit?
	if fi, err := os.Stat(thumb); err == nil && fi.Mode().IsRegular() {
		metrics.ThumbHits.Inc()
		s.serveFile(w, r, thumb, fi)
		return nil
	}

	start := time.Now()
	b := s.ensureBuild(srcAbs)
	b.wg.Wait()
	if b.err != nil {
		metrics.ThumbBuilds.WithLabelValues("error").Inc()
		s.log.Warnf("build error src=%q err=%v", srcAbs, b.err)
		http.Error(w, "thumb error", http.StatusInternalServerError)
		return b.err
	}
	metrics.ThumbBuilds.WithLabelValues("ok").Inc()
	if s.log.Enabled(logx.Debug) {
		s.log.Debugf("on-demand built src=%q dur=%s", srcAbs, time.Since(start))
	}

	if fi, err := os.Stat(thumb); err == nil && fi.Mode().IsRegular() {
		s.serveFile(w, r, thumb, fi)
		return nil
	}
	http.NotFound(w, r)
	return nil
}

func (s *Service) ensureBuild(srcAbs string) *build {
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
		err := s.doBuild(srcAbs)
		s.mu.Lock()
		delete(s.builds, srcAbs)
		s.mu.Unlock()
		b.err = err

		if s.log.Enabled(logx.Debug) {
			s.log.Debugf("build end   src=%q err=%v", srcAbs, err)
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
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	w.Header().Set("Last-Modified", fi.ModTime().UTC().Format(http.TimeFormat))

	http.ServeContent(w, r, filepath.Base(path), fi.ModTime(), f)
}

func (s *Service) doBuild(srcAbs string) error {
	in, err := os.Open(srcAbs)
	if err != nil {
		return err
	}
	defer in.Close()

	img, _, err := image.Decode(in)
	if err != nil {
		return err
	}

	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	nw, nh := fit(w, h, s.maxW, s.maxH)

	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Over, nil)

	outPath := s.thumbPath(srcAbs)
	tmp := outPath + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = jpeg.Encode(out, dst, &jpeg.Options{Quality: s.jpgQ})
	cerr := out.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}

	// Verifikation + Debug
	if fi, statErr := os.Stat(outPath); statErr == nil && s.log != nil && s.log.Enabled(logx.Debug) {
		s.log.Debugf(`thumb written path=%q size=%dB`, outPath, fi.Size())
	}
	return nil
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
