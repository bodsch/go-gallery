package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"bodsch.me/gallery/internal/logx"
	"bodsch.me/gallery/internal/metrics"
)

type Manager struct {
	dir         string
	ttl         time.Duration
	maxBytes    int64
	every       time.Duration
	touchThresh time.Duration
	log         *logx.Logger
	janitorOnce sync.Once
}

func New(dir string) *Manager {
	if dir == "" {
		panic("cache.New: dir must not be empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	metrics.SetCacheInfoDir(dir)
	return &Manager{
		dir:         filepath.Clean(dir),
		touchThresh: 30 * time.Minute,
		log:         logx.Module("cache"),
	}
}

func (m *Manager) Dir() string { return m.dir }

// Hash über relativen Pfad
func (m *Manager) PathFor(root, srcAbs string) string {
	rel := srcAbs
	root = filepath.Clean(root)
	srcAbs = filepath.Clean(srcAbs)
	if strings.HasPrefix(srcAbs, root+string(os.PathSeparator)) {
		if r, err := filepath.Rel(root, srcAbs); err == nil {
			rel = filepath.ToSlash(r)
		}
	}
	h := sha256.Sum256([]byte(rel))
	name := hex.EncodeToString(h[:]) + ".jpg"
	return filepath.Join(m.dir, name)
}

func (m *Manager) Has(path string) (os.FileInfo, bool) {
	fi, err := os.Stat(path)
	return fi, err == nil && fi.Mode().IsRegular()
}

func (m *Manager) Serve(w http.ResponseWriter, r *http.Request, path string, fi os.FileInfo) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	w.Header().Set("Last-Modified", fi.ModTime().UTC().Format(http.TimeFormat))
	// ETag ermöglicht bedingte Requests (If-None-Match → 304); ServeContent
	// wertet den Header selbstständig aus.
	w.Header().Set("Etag", httpETag(fi))
	http.ServeContent(w, r, filepath.Base(path), fi.ModTime(), f)
}

// httpETag bildet einen starken Validator aus Dateigröße und ModTime.
func httpETag(fi os.FileInfo) string {
	return fmt.Sprintf(`"%x-%x"`, fi.Size(), fi.ModTime().UnixNano())
}

func (m *Manager) CommitTemp(tmp, final string) error {
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if fi, err := os.Stat(final); err == nil && m.log.Enabled(logx.Debug) {
		m.log.Debugf(`cache wrote path=%q size=%dB`, final, fi.Size())
	}
	return nil
}

func (m *Manager) TouchIfOld(path string) {
	if m.touchThresh <= 0 {
		return
	}
	if fi, err := os.Stat(path); err == nil {
		now := time.Now()
		if now.Sub(fi.ModTime()) > m.touchThresh {
			_ = os.Chtimes(path, now, now)
		}
	}
}

// EnableJanitor: startet Ticker und läuft EINMAL sofort.
func (m *Manager) EnableJanitor(ttl time.Duration, maxBytes int64, every time.Duration) {
	if every <= 0 {
		every = 15 * time.Minute
	}
	m.ttl, m.maxBytes, m.every = ttl, maxBytes, every
	// sofortiger Lauf für direkte Sichtbarkeit
	go m.runJanitor()
	m.janitorOnce.Do(func() { go m.janitorLoop() })
}

func (m *Manager) RunOnce() { m.runJanitor() } // manuell triggerbar

func (m *Manager) janitorLoop() {
	t := time.NewTicker(m.every)
	defer t.Stop()
	for range t.C {
		m.runJanitor()
	}
}

func (m *Manager) runJanitor() {
	start := time.Now()
	if m.log != nil {
		m.log.Infof("janitor: start dir=%s ttl=%s max=%dB interval=%s",
			m.dir, m.ttl.String(), m.maxBytes, m.every.String())
	}

	type entry struct {
		path string
		size int64
		mod  time.Time
	}
	var files []entry
	var total int64

	filepath.WalkDir(m.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, ".tmp") {
			return nil
		}
		if fi, err := os.Stat(p); err == nil {
			files = append(files, entry{p, fi.Size(), fi.ModTime()})
			total += fi.Size()
		}
		return nil
	})
	metrics.SetCacheFiles(len(files))
	metrics.SetCacheSizeBytes(total)

	evicted := 0

	// TTL
	if m.ttl > 0 {
		cut := time.Now().Add(-m.ttl)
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
		// Re-scan
		files = files[:0]
		total = 0
		filepath.WalkDir(m.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(p, ".tmp") {
				return nil
			}
			if fi, err := os.Stat(p); err == nil {
				files = append(files, entry{p, fi.Size(), fi.ModTime()})
				total += fi.Size()
			}
			return nil
		})
	}

	// LRU
	if m.maxBytes > 0 && total > m.maxBytes {
		sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
		for _, e := range files {
			if total <= m.maxBytes {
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

	if m.log != nil {
		m.log.Infof("janitor: end evicted=%d total=%dB dur=%s", evicted, total, time.Since(start))
	}
	metrics.JanitorRuns.Inc()
}
