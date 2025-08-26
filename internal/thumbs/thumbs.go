// Package thumbs erzeugt, cached und liefert Thumbnail-Bilder.
//
// Kernfunktionen:
//   - On-Demand-Erzeugung bei /thumbs/...-Anfragen (Serve)
//   - Asynchrones Vorbereiten via Worker-Pool (Schedule + interne Queue)
//   - Zentraler Dateicache über cache.Manager inkl. TTL/LRU-Janitor
//   - Prometheus-Metriken (Builds, Hits, aktive Builds)
//
// Thread-Sicherheit:
//   - singleflight-ähnliche Steuerung pro Quelle (builds-Map + WaitGroup)
//   - aktive Build-Jobs zusätzlich in activeSet für Metrik "building"
package thumbs

import (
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

	"example.com/gallery/internal/cache"
	"example.com/gallery/internal/logx"
	"example.com/gallery/internal/metrics"
)

// Service kapselt Thumbnail-Erzeugung und -Auslieferung.
//
// Lebenszyklus:
//   - New(...) erstellt Service, initialisiert Cache + Worker
//   - EnableJanitor(...) optionaler TTL/LRU-Cleanup
//   - Schedule(...) reiht Quellen zur asynchronen Erzeugung ein
//   - Serve(...) liefert vorhandene Thumbs sofort oder erzeugt on-demand
type Service struct {
	// root: erlaubter Wurzelpfad (Sicherheitsgrenze).
	root string
	// maxW/maxH: maximale Thumbnail-Abmessungen.
	maxW int
	maxH int
	// jpgQ: JPEG-Qualität (1..100).
	jpgQ int

	// builds: Singleflight-Map pro srcAbs, damit parallele Anfragen nur
	// einen physikalischen Build auslösen.
	mu     sync.Mutex
	builds map[string]*build

	// Worker-Pool und Queue für asynchrones Vorwärmen.
	once      sync.Once
	workers   int
	queue     chan string
	activeMu  sync.Mutex
	activeSet map[string]struct{}

	// Zentraler Dateicache und Logger.
	c *cache.Manager
	l *logx.Logger
}

// build ist der Singleflight-Container für einen Quellpfad.
type build struct {
	wg  sync.WaitGroup
	err error
}

// New erstellt einen Service.
//
// Parameter:
//   - root:   Bilder-Root (muss Präfix aller Quellen sein)
//   - cacheDir: zentrales Cache-Verzeichnis
//   - maxW/H: maximale Thumbnail-Abmessungen
func New(root string, cacheDir string, maxW, maxH int) *Service {
	cm := cache.New(cacheDir)
	s := &Service{
		root:      filepath.Clean(root),
		maxW:      maxW,
		maxH:      maxH,
		jpgQ:      82,
		builds:    make(map[string]*build),
		workers:   8,
		activeSet: make(map[string]struct{}),
		c:         cm,
		l:         logx.Module("thumbs"),
	}
	s.startWorkers()
	return s
}

// SetWorkers setzt die Zielgröße des Worker-Pools für asynchrone Builds.
func (s *Service) SetWorkers(n int) {
	if n < 1 {
		n = 1
	}
	s.workers = n
}

// EnableJanitor aktiviert TTL-/LRU-Reinigung im Cache-Manager.
func (s *Service) EnableJanitor(ttl time.Duration, maxBytes int64, every time.Duration) {
	s.c.EnableJanitor(ttl, maxBytes, every)
}

// Cache gibt den zugrunde liegenden Cache-Manager zurück.
func (s *Service) Cache() *cache.Manager { return s.c }

// startWorkers initialisiert einmalig Queue und Worker-Goroutinen.
func (s *Service) startWorkers() {
	s.once.Do(func() {
		s.queue = make(chan string, 1024)
		for i := 0; i < s.workers; i++ {
			go s.worker(i)
		}
	})
}

// worker entnimmt Quellen aus der Queue, triggert den Build und
// aktualisiert Metriken zum aktiven Bauen.
func (s *Service) worker(id int) {
	for src := range s.queue {
		if s.l.Enabled(logx.Debug) {
			s.l.Debugf(`worker=%d picked src=%q`, id, src)
		}
		b := s.ensureBuild(id, src)
		b.wg.Wait()
		s.activeMu.Lock()
		delete(s.activeSet, src)
		metrics.SetThumbsBuilding(len(s.activeSet))
		s.activeMu.Unlock()
	}
}

// Schedule reiht eine Quelle zur asynchronen Thumbnail-Erzeugung ein.
// Quellen außerhalb von root werden verworfen. Bereits vorhandene
// Thumbs werden nicht erneut gequeued.
func (s *Service) Schedule(srcAbs string) {
	srcAbs = filepath.Clean(srcAbs)
	if !strings.HasPrefix(srcAbs, s.root+string(os.PathSeparator)) && srcAbs != s.root {
		if s.l.Enabled(logx.Debug) {
			s.l.Debugf(`skip schedule outside root src=%q root=%q`, srcAbs, s.root)
		}
		return
	}
	thumb := s.c.PathFor(s.root, srcAbs)
	if fi, ok := s.c.Has(thumb); ok && fi.Mode().IsRegular() {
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
	if s.l.Enabled(logx.Debug) {
		s.l.Debugf(`queued src=%q`, srcAbs)
	}
	select {
	case s.queue <- srcAbs:
	default:
		// Fallback: Queue voll → sofortiger Build im Hintergrund.
		if s.l.Enabled(logx.Debug) {
			s.l.Debugf(`queue full, immediate build src=%q`, srcAbs)
		}
		s.ensureBuild(-1, srcAbs)
	}
}

// Serve liefert ein Thumbnail. Falls nicht vorhanden, wird on-demand gebaut.
// Bei Cache-Treffer wird ein Hit gezählt und Last-Access aktualisiert.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, srcAbs string) error {
	srcAbs = filepath.Clean(srcAbs)
	if !strings.HasPrefix(srcAbs, s.root+string(os.PathSeparator)) && srcAbs != s.root {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil
	}
	thumb := s.c.PathFor(s.root, srcAbs)
	if fi, ok := s.c.Has(thumb); ok {
		s.c.TouchIfOld(thumb)
		metrics.ThumbsCacheHits.Inc() // Cache-Hit zählen
		s.c.Serve(w, r, thumb, fi)
		return nil
	}
	start := time.Now()
	b := s.ensureBuild(-1, srcAbs)
	b.wg.Wait()
	if b.err != nil {
		metrics.ThumbBuilds.WithLabelValues("error").Inc()
		s.l.Warnf(`on-demand build error src=%q err=%v`, srcAbs, b.err)
		http.Error(w, "thumb error", http.StatusInternalServerError)
		return b.err
	}
	metrics.ThumbBuilds.WithLabelValues("ok").Inc()
	if s.l.Enabled(logx.Debug) {
		s.l.Debugf(`on-demand built src=%q dur=%s`, srcAbs, time.Since(start))
	}
	if fi, ok := s.c.Has(thumb); ok {
		s.c.Serve(w, r, thumb, fi)
		return nil
	}
	http.NotFound(w, r)
	return nil
}

// ensureBuild liefert das Build-Objekt für srcAbs. Falls kein Build aktiv ist,
// wird ein neuer Build-Job gestartet (singleflight-Verhalten).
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
		if s.l.Enabled(logx.Debug) {
			if workerID >= 0 {
				s.l.Debugf(`worker=%d start src=%q`, workerID, srcAbs)
			} else {
				s.l.Debugf(`build start src=%q`, srcAbs)
			}
		}
		err := s.doBuild(srcAbs)
		s.mu.Lock()
		delete(s.builds, srcAbs)
		s.mu.Unlock()
		b.err = err
		if s.l.Enabled(logx.Debug) {
			if workerID >= 0 {
				s.l.Debugf(`worker=%d end   src=%q err=%v`, workerID, srcAbs, err)
			} else {
				s.l.Debugf(`build end   src=%q err=%v`, srcAbs, err)
			}
		}
	}()
	return b
}

// doBuild führt die eigentliche Bildverkleinerung aus und committed die
// temporäre Datei in den Cache. Skalierung via CatmullRom.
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
	outPath := s.c.PathFor(s.root, srcAbs)
	tmp := outPath + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = jpeg.Encode(out, dst, &jpeg.Options{Quality: s.jpgQ})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return s.c.CommitTemp(tmp, outPath)
}

// fit berechnet Zielbreite/-höhe mit Erhalt des Seitenverhältnisses.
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

// ---------------------- PREWARM ----------------------

// imgExt enthält erlaubte Eingabe-Formate für Prewarm.
var imgExt = map[string]struct{}{
	".jpg": {}, ".jpeg": {}, ".png": {}, ".gif": {}, ".webp": {}, ".tif": {}, ".tiff": {},
}

// PrewarmDirs reiht initial eine begrenzte Anzahl Bilder je Album-Verzeichnis
// zur Thumbnail-Erzeugung ein. Optional rekursiv. Läuft asynchron.
func (s *Service) PrewarmDirs(dirs []string, perAlbum, total int, recursive bool, delay time.Duration) {
	if perAlbum <= 0 {
		perAlbum = 24
	}
	go func() {
		if delay > 0 {
			time.Sleep(delay)
		}
		start := time.Now()
		s.l.Infof("prewarm: start albums=%d per_album=%d total=%d recursive=%v", len(dirs), perAlbum, total, recursive)
		enq := 0
		for _, d := range dirs {
			d = filepath.Clean(d)
			if !strings.HasPrefix(d, s.root+string(os.PathSeparator)) && d != s.root {
				if s.l.Enabled(logx.Debug) {
					s.l.Debugf("prewarm: skip outside root dir=%q", d)
				}
				continue
			}
			n := s.prewarmOne(d, perAlbum, recursive)
			enq += n
			if total > 0 && enq >= total {
				break
			}
		}
		s.l.Infof("prewarm: done queued=%d dur=%s", enq, time.Since(start))
	}()
}

// prewarmOne reiht bis zu "per" Dateien aus einem Verzeichnis ein.
// Nicht rekursiv: einfache Dir-Liste. Rekursiv: WalkDir mit Limit pro Verzeichnis.
func (s *Service) prewarmOne(dir string, per int, recursive bool) int {
	count := 0
	if !recursive {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return 0
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if _, ok := imgExt[ext]; !ok {
				continue
			}
			src := filepath.Join(dir, e.Name())
			if fi, ok := s.c.Has(s.c.PathFor(s.root, src)); ok && fi.Mode().IsRegular() {
				continue
			}
			s.Schedule(src)
			count++
			if count >= per {
				break
			}
		}
		return count
	}
	// recursive
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if _, ok := imgExt[ext]; !ok {
			return nil
		}
		if fi, ok := s.c.Has(s.c.PathFor(s.root, p)); ok && fi.Mode().IsRegular() {
			return nil
		}
		s.Schedule(p)
		count++
		if count >= per {
			return filepath.SkipDir
		}
		return nil
	})
	return count
}
