package metrics

import (
	"net/http"
	"strconv"
	// "time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	HTTPRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "gallery_http_requests_total",
			Help:      "HTTP requests",
		},
		[]string{"method", "path", "status"},
	)
	/*
		HTTPDuration = prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "gallery",
				Name:      "http_request_duration_ms",
				Help:      "HTTP request duration in ms.",
				Buckets:   []float64{5, 10, 25, 50, 100},
			},
			[]string{"path", "method"},
		)
	*/
	ThumbHits = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "gallery_thumbs_cache_hits_total",
			Help:      "Thumbnail cache hits",
		},
	)
	ThumbBuilds = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "gallery_thumbs_build_total",
			Help:      "Thumbnail builds",
		},
		[]string{"result"},
	) // ok|error
	ThumbsBuilding = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "gallery_thumbs_building",
			Help:      "Currently building thumbnails",
		},
	)

	LDAPBinds = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "gallery_ldap_binds_total",
			Help:      "LDAP user binds",
		},
		[]string{"result"},
	) // ok|error

	VisibleAlbums = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "gallery_visible_albums",
			Help:      "Albums visible on index for current request",
		},
	)
	ActiveSessions = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "gallery_active_sessions",
			Help:      "Approx active sessions",
		},
	)

	// Cache
	CacheFiles = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "gallery_cache_files",
			Help:      "Number of files in thumbnail cache",
		},
	)
	CacheSizeBytes = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "gallery_cache_size_bytes",
			Help:      "Total size of thumbnail cache in bytes",
		},
	)
	CacheEvictions = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "gallery_cache_evictions_total",
			Help:      "Cache evictions by reason",
		},
		[]string{"reason"}, // ttl|lru|error
	)
	JanitorRuns = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: "gallery",
			Name:      "gallery_cache_janitor_runs_total",
			Help:      "Cache janitor runs",
		},
	)

	// Info-Gauge mit Label für das tatsächlich verwendete Cache-Verzeichnis
	CacheInfo = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "gallery",
			Name:      "gallery_cache_info",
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
		[]string{"backend", "result"}, // result: ok | nomatch | error
	)
)

func Init() {
	prometheus.MustRegister(
		HTTPRequests,
		//HTTPDuration,
		ThumbHits, ThumbBuilds, ThumbsBuilding,
		LDAPBinds,
		VisibleAlbums, ActiveSessions,
		CacheFiles, CacheSizeBytes, CacheEvictions, JanitorRuns, CacheInfo,
		authBackendTotal,
	)
}

func Handler() http.Handler { return promhttp.Handler() }

func WrapHTTP(next http.Handler) http.Handler {
	type rwc struct {
		http.ResponseWriter
		status int
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// start := time.Now()
		ww := &rwc{ResponseWriter: w, status: 200}
		next.ServeHTTP(ww, r)
		if ww.status == 0 {
			ww.status = 200
		}
		HTTPRequests.WithLabelValues(r.URL.Path, r.Method, strconv.Itoa(ww.status)).Inc()
		// HTTPDuration.WithLabelValues(r.URL.Path, r.Method).Observe(time.Since(start).Seconds())
	})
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
