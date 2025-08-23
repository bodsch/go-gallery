package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	HTTPRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{Name: "gallery_http_requests_total", Help: "HTTP requests"},
		[]string{"path", "method", "status"},
	)
	HTTPDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "gallery_http_request_duration_seconds",
			Help:    "HTTP request duration seconds",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"path", "method"},
	)
	ThumbHits = prometheus.NewCounter(
		prometheus.CounterOpts{Name: "gallery_thumbs_cache_hits_total", Help: "Thumbnail cache hits"},
	)
	ThumbBuilds = prometheus.NewCounterVec(
		prometheus.CounterOpts{Name: "gallery_thumbs_build_total", Help: "Thumbnail builds"},
		[]string{"result"}, // ok|error
	)
	LDAPBinds = prometheus.NewCounterVec(
		prometheus.CounterOpts{Name: "gallery_ldap_binds_total", Help: "LDAP user binds"},
		[]string{"result"}, // ok|error
	)
)

func Init() {
	prometheus.MustRegister(HTTPRequests, HTTPDuration, ThumbHits, ThumbBuilds, LDAPBinds)
}

func Handler() http.Handler { return promhttp.Handler() }

// WrapHTTP misst Dauer und zählt Requests. Einhängen in main.
func WrapHTTP(next http.Handler) http.Handler {
	type rwc struct {
		http.ResponseWriter
		status int
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := &rwc{ResponseWriter: w, status: 200}
		// Status abgreifen
		if hw, ok := w.(interface{ WriteHeader(int) }); ok {
			_ = hw
		}
		w = ww
		next.ServeHTTP(w, r)
		dur := time.Since(start).Seconds()
		path := r.URL.Path
		method := r.Method
		status := ww.status
		if status == 0 {
			status = 200
		}
		HTTPRequests.WithLabelValues(path, method, strconv.Itoa(status)).Inc()
		HTTPDuration.WithLabelValues(path, method).Observe(dur)
	})
}
