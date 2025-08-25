package metrics

import (
	"net/http"
	"strconv"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	HTTPRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "http_requests_total",
			Help:      "HTTP requests",
		},
		[]string{"method", "path", "status"},
	)

	ThumbsCacheHits = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "thumbs_cache_hits_total",
			Help:      "Thumbnail cache hits",
		},
	)
	ThumbBuilds = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "thumbs_build_total",
			Help:      "Thumbnail builds",
		},
		[]string{"result"}, // ok|error
	)
	ThumbsBuilding = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "thumbs_building",
			Help:      "Currently building thumbnails",
		},
	)

	LDAPBinds = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "ldap_binds_total",
			Help:      "LDAP user binds",
		},
		[]string{"result"}, // ok|error
	)

	VisibleAlbums = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "visible_albums",
			Help:      "Albums visible on index for current request",
		},
	)
	ActiveSessions = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "active_sessions",
			Help:      "Approx active sessions",
		},
	)

	// Cache
	CacheFiles = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "cache_files",
			Help:      "Number of files in thumbnail cache",
		},
	)
	CacheSizeBytes = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "cache_size_bytes",
			Help:      "Total size of thumbnail cache in bytes",
		},
	)
	CacheEvictions = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "cache_evictions_total",
			Help:      "Cache evictions by reason",
		},
		[]string{"reason"}, // ttl|lru|error
	)
	JanitorRuns = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "cache_janitor_runs_total",
			Help:      "Cache janitor runs",
		},
	)

	// Info-Gauge mit Label für das tatsächlich verwendete Cache-Verzeichnis
	CacheInfo = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "cache_info",
			Help:      "Static info about cache directory",
		},
		[]string{"dir"},
	)

	authBackendTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "auth_backend_total",
			Help:      "Authentication attempts by backend and result.",
		},
		[]string{"backend", "result"}, // ok|nomatch|error
	)

	loginAttempts = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "login_attempts_total",
			Help:      "Login attempts by result.",
		},
		[]string{"result"}, // ok|invalid|csrf|ratelimit|error
	)
)

func Init() {
	prometheus.MustRegister(
		HTTPRequests,
		ThumbsCacheHits, ThumbBuilds, ThumbsBuilding,
		LDAPBinds,
		VisibleAlbums, ActiveSessions,
		CacheFiles, CacheSizeBytes, CacheEvictions, JanitorRuns, CacheInfo,
		authBackendTotal,
		loginAttempts,
	)
}

func Handler() http.Handler { return promhttp.Handler() }

func WrapHTTP(next http.Handler) http.Handler {
	type rwc struct {
		http.ResponseWriter
		status int
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := &rwc{ResponseWriter: w, status: 200}
		// Status mitschneiden
		ww.ResponseWriter = struct{ http.ResponseWriter }{ww.ResponseWriter}
		ww2 := &struct{ *rwc }{ww}
		// eigenes WriteHeader
		ww2.rwc = &rwc{ResponseWriter: w, status: 200}
		// einfacher: Shadow-Writer mit WriteHeader
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		HTTPRequests.WithLabelValues(r.Method, r.URL.Path, strconv.Itoa(sw.status)).Inc()
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func SetVisibleAlbums(n int)     { VisibleAlbums.Set(float64(n)) }
func SetActiveSessions(n int)    { ActiveSessions.Set(float64(n)) }
func SetThumbsBuilding(n int)    { ThumbsBuilding.Set(float64(n)) }
func SetCacheFiles(n int)        { CacheFiles.Set(float64(n)) }
func SetCacheSizeBytes(n int64)  { CacheSizeBytes.Set(float64(n)) }
func SetCacheInfoDir(dir string) { CacheInfo.WithLabelValues(dir).Set(1) }

func RecordAuthBackend(backend, result string) {
	authBackendTotal.WithLabelValues(backend, result).Inc()
}

func RecordLogin(result string) {
	switch result {
	case "ok", "invalid", "csrf", "ratelimit", "error":
	default:
		result = "error"
	}
	loginAttempts.WithLabelValues(result).Inc()
}
