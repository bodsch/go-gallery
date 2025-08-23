package thumbs

import (
	"crypto/sha256"
	"encoding/hex"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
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
	activeSet map[string]struct{}

	// Janitor
	ttl          time.Duration
	maxBytes     int64
	janitorEvery time.Duration
	janitorOnce  sync.Once
	touchThresh  time.Duration

	log *logx.Logger
}

type build struct {
	wg  sync.WaitGroup
	err error
}

func New(root string, cacheDir string, maxW, maxH int) *Service {
	cache := cacheDir
	if cache == "" {
		cache = filepath.Join(root, ".thumbs")
	}
	_ = os.MkdirAll(cache, 0o755)

	s := &Service{
		root:        filepath.Clean(root),
		cache:       filepath.Clean(cache),
		maxW:        maxW,
		maxH:        maxH,
		jpgQ:        82,
		builds:      make(map[string]*build),
		workers:     8,
		activeSet:   make(map[string]struct{}),
		touchThresh: 30 * time.Minute,
		log:         logx.Module("thumbs"),
	}
	s.startWorkers()
	return s
}

// Janitor aktivieren. ttl/maxBytes = 0 → jeweilige Regel aus.
func (s *Service) EnableJanitor(ttl time.Duration, maxBytes int64, every time.Duration) {
	if every <= 0 {
		every = 15 * time.Minute
	}
	s.ttl = ttl
	s.maxBytes = maxBytes
	s.janitorEvery = every
	s.janitorOnce.Do(func() {
		go s.janitorLoop()
	})
}

func (s *Service) janitorLoop() {
	t := time.NewTicker(s.janitorEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.runJanitor()
		}
	}
}

func (s *Service) runJanitor() {
	start := time.Now()
	type entry struct {
		path string
		size int64
		mod  time.Time
	}
	var files []entry
	var total int64

	filepath.WalkDir(s.cache, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(p, ".tmp") {
			return nil
		}
		fi, err := os.Stat(p)
		if err != nil {
			return nil
		}
		files = append(files, entry{path: p, size: fi.Size(), mod: fi.ModTime()})
		total += fi.Size()
		return nil
	})

	metrics.SetCacheFiles(len(files))
	metrics.SetCacheSizeBytes(total)

	evicted := 0

	// TTL
	if s.ttl > 0 {
		cut := time.Now().Add(-s.ttl)
		for _, e := range files {
			if e.mod.Before(cut) {
				if err := os.Remove(e.path); err == nil {
					evicted++
					metrics.CacheEvictions.WithLabelValues("ttl").Inc()
					total -= e.size
				} else {
					metrics.CacheEvictions.WithLabelValues("error").Inc()
				}
			}
		}
		// Re-scan after TTL purge for accurate list
		files = files[:0]
		total = 0
		filepath.WalkDir(s.cache, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(p, ".tmp") {
				return nil
			}
			fi, err := os.Stat(p)
			if err != nil {
				return nil
			}
			files = append(files, entry{path: p, size: fi.Size(), mod: fi.ModTime()})
			total += fi.Size()
			return nil
		})
	}

	// LRU by mtime
	if s.maxBytes > 0 && total > s.maxBytes {
		sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
		for _, e := range files {
			if total <= s.maxBytes {
				break
			}
			if err := os.Remove(e.path); err == nil {
				evicted++
				total -= e.size
				metrics.CacheEvictions.WithLabelValues("lru").Inc()
			} else {
				metrics.CacheEvictions.WithLabelValues("error").Inc()
			}
		}
	}

	metrics.SetCacheFiles(len(files))
	metrics.SetCacheSizeBytes(total)
	if s.log.Enabled(logx.Debug) {
		s.log.Debugf("janitor: evicted=%d total=%dB dur=%s", evicted, total, time.Since(start))
	}
	metrics.JanitorRuns.Inc()
}

// ---------------- Worker/Build ----------------

func (s *Service) SetWorkers(n int) {
	if n < 1 {
		n = 1
	}
	s.workers = n
}

func (s *Service) startWorkers() {
	s.once.Do(func() {
		s.queue = make(chan string, 1024)
		for i := 0; i < s.workers; i++ {
			go s.worker(i)
		}
	})
}

func (s *Service) worker(id int) {
	for src := range s.queue {
		if s.log.Enabled(logx.Debug) {
			s.log.Debugf(`worker=%d picked src=%q`, id, src)
		}
		b := s.ensureBuild(id, src)
		b.wg.Wait()
		s.activeMu.Lock()
		delete(s.activeSet, src)
		metrics.SetThumbsBuilding(len(s.activeSet))
		s.activeMu.Unlock()
	}
}

// Schedule: nur Quellen unterhalb von root zulassen
func (s *Service) Schedule(srcAbs string) {
	srcAbs = filepath.Clean(srcAbs)
	if !strings.HasPrefix(srcAbs, s.root+string(os.PathSeparator)) && srcAbs != s.root {
		if s.log.Enabled(logx.Debug) {
			s.log.Debugf(`skip schedule outside root src=%q root=%q`, srcAbs, s.root)
		}
		return
	}
	if fi, err := os.Stat(s.thumbPath(srcAbs)); err == nil && fi.Mode().IsRegular() {
		return
	}
	s.activeMu.Lock()
	if _, ok := s.activeSet[srcAbs]; ok {
		s.activeMu.Unlock()
		return
	}
	s.activeSet[srcAbs] = struct{}{}
	metrics.SetThumbsBuilding(len(s.activeSet))
	s.activeMu.Unlock()

	if s.log.Enabled(logx.Debug) {
		s.log.Debugf(`queued src=%q`, srcAbs)
	}
	select {
	case s.queue <- srcAbs:
	default:
		if s.log.Enabled(logx.Debug) {
			s.log.Debugf(`queue full, immediate build src=%q`, srcAbs)
		}
		s.ensureBuild(-1, srcAbs)
	}
}

func (s *Service) Serve(w http.ResponseWriter, r *http.Request, srcAbs string) error {
	srcAbs = filepath.Clean(srcAbs)
	if !strings.HasPrefix(srcAbs, s.root+string(os.PathSeparator)) && srcAbs != s.root {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil
	}
	thumb := s.thumbPath(srcAbs)

	// Cache hit: optional LRU touch
	if fi, err := os.Stat(thumb); err == nil && fi.Mode().IsRegular() {
		now := time.Now()
		if s.touchThresh > 0 && now.Sub(fi.ModTime()) > s.touchThresh {
			_ = os.Chtimes(thumb, now, now) // LRU via mtime
		}
		metrics.ThumbHits.Inc()
		s.serveFile(w, r, thumb, fi)
		return nil
	}

	start := time.Now()
	b := s.ensureBuild(-1, srcAbs)
	b.wg.Wait()
	if b.err != nil {
		metrics.ThumbBuilds.WithLabelValues("error").Inc()
		s.log.Warnf(`on-demand build error src=%q err=%v`, srcAbs, b.err)
		http.Error(w, "thumb error", http.StatusInternalServerError)
		return b.err
	}
	metrics.ThumbBuilds.WithLabelValues("ok").Inc()
	if s.log.Enabled(logx.Debug) {
		s.log.Debugf(`on-demand built src=%q dur=%s`, srcAbs, time.Since(start))
	}

	if fi, err := os.Stat(thumb); err == nil && fi.Mode().IsRegular() {
		s.serveFile(w, r, thumb, fi)
		return nil
	}
	http.NotFound(w, r)
	return nil
}

func (s *Service) ensureBuild(workerID int, srcAbs string) *build {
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
			if workerID >= 0 {
				s.log.Debugf(`worker=%d start src=%q`, workerID, srcAbs)
			} else {
				s.log.Debugf(`build start src=%q`, srcAbs)
			}
		}
		err := s.doBuild(srcAbs)
		s.mu.Lock()
		delete(s.builds, srcAbs)
		s.mu.Unlock()
		b.err = err
		if s.log.Enabled(logx.Debug) {
			if workerID >= 0 {
				s.log.Debugf(`worker=%d end   src=%q err=%v`, workerID, srcAbs, err)
			} else {
				s.log.Debugf(`build end   src=%q err=%v`, srcAbs, err)
			}
		}
	}()

	return b
}

func (s *Service) thumbPath(srcAbs string) string {
	rel := srcAbs
	if strings.HasPrefix(srcAbs, s.root+string(os.PathSeparator)) {
		if r, err := filepath.Rel(s.root, srcAbs); err == nil {
			rel = filepath.ToSlash(r)
		}
	}
	h := sha256.Sum256([]byte(rel))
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
	if fi, statErr := os.Stat(outPath); statErr == nil && s.log.Enabled(logx.Debug) {
		s.log.Debugf(`wrote thumb path=%q size=%dB`, outPath, fi.Size())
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
