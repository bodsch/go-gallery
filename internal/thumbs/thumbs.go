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

	mu     sync.Mutex
	builds map[string]*build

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
	if !strings.HasPrefix(srcAbs, s.root) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil
	}
	thumb := s.thumbPath(srcAbs)

	if fi, err := os.Stat(thumb); err == nil && fi.Mode().IsRegular() {
		metrics.ThumbHits.Inc()
		s.serveFile(w, r, thumb, fi)
		return nil
	}

	b := s.getOrCreateBuild(srcAbs)
	start := time.Now()
	b.wg.Wait()
	if b.err != nil {
		metrics.ThumbBuilds.WithLabelValues("error").Inc()
		s.log.Warnf("build error src=%q err=%v", srcAbs, b.err)
		http.Error(w, "thumb error", http.StatusInternalServerError)
		return b.err
	}
	metrics.ThumbBuilds.WithLabelValues("ok").Inc()
	if s.log.Enabled(logx.Debug) {
		s.log.Debugf("built src=%q dur=%s", srcAbs, time.Since(start))
	}

	if fi, err := os.Stat(thumb); err == nil {
		s.serveFile(w, r, thumb, fi)
		return nil
	}
	http.NotFound(w, r)
	return nil
}

func (s *Service) getOrCreateBuild(srcAbs string) *build {
	s.mu.Lock()
	if b, ok := s.builds[srcAbs]; ok {
		s.mu.Unlock()
		return b
	}
	b := &build{}
	b.wg.Add(1)
	s.builds[srcAbs] = b
	metrics.SetThumbsBuilding(len(s.builds))
	s.mu.Unlock()

	go func() {
		defer b.wg.Done()
		if s.log.Enabled(logx.Debug) {
			s.log.Debugf("build start src=%q", srcAbs)
		}
		b.err = s.build(srcAbs)
		s.mu.Lock()
		delete(s.builds, srcAbs)
		metrics.SetThumbsBuilding(len(s.builds))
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

func (s *Service) build(srcAbs string) error {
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
