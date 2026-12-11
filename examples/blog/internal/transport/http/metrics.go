package http

import (
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/example/blog/internal/pkg/errors"
	"github.com/example/blog/internal/pkg/logger"
)

var (
	// Latency histogram with finer-grained buckets for ad-tech / sub-100ms SLOs.
	// DefBuckets start at 5ms — too coarse for bid evaluation (target < 10ms).
	httpDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "http_request_duration_seconds",
		Help:    "Duration of HTTP requests.",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.2, 0.5, 1.0, 2.5, 5.0, 10.0},
	}, []string{"path", "method", "status"})

	httpRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total",
		Help: "Total number of HTTP requests.",
	}, []string{"path", "method", "status"})

	// httpInflight tracks current in-flight requests per route — key metric for latency budgets.
	// Alert when inflight > max_concurrent threshold to detect backpressure events.
	httpInflight = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "http_requests_inflight",
		Help: "Current number of in-flight HTTP requests.",
	}, []string{"path", "method"})

	// concurrencyShed counts requests rejected by ConcurrencyMiddleware (503 responses).
	// Non-zero values indicate the service is running at capacity.
	concurrencyShed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_concurrency_shed_total",
		Help: "Requests dropped by concurrency limiter (503).",
	}, []string{"path"})

	// panicsRecovered counts panics the safety nets caught (logger.Recovered):
	// any non-zero rate is a bug to fix, even though the process survived it.
	panicsRecovered = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ang_panics_recovered_total",
		Help: "Panics recovered by the generated safety nets, by goroutine kind and handler.",
	}, []string{"component", "name"})

	// eventHandlerErrors counts errors returned by background handlers (event
	// subscribers), which have no caller that would otherwise see them.
	eventHandlerErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ang_event_handler_errors_total",
		Help: "Errors returned by background (event) handlers.",
	}, []string{"component", "name"})
)

func init() {
	logger.SetPanicHook(func(component, name string) { panicsRecovered.WithLabelValues(component, name).Inc() })
	logger.SetHandlerErrorHook(func(component, name string) { eventHandlerErrors.WithLabelValues(component, name).Inc() })
}

// RecoverMiddleware answers a request whose handler panicked with a 500
// problem response and logs the panic with its stack (logger.Recovered), so
// one bad request never takes the process down. http.ErrAbortHandler keeps
// its meaning (abort the response silently).
func RecoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			route, safePath := requestRoute(r)
			if route == "" {
				route = safePath
			}
			logger.Recovered("http", r.Method+" "+route, rec)
			// A hijacked (WebSocket) connection has no response to write.
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				return
			}
			errors.WriteError(w, r, errors.New(http.StatusInternalServerError, "Internal Server Error", "internal error"))
		}()
		next.ServeHTTP(w, r)
	})
}

// MetricsMiddleware records RED metrics + inflight gauge (for latency budget monitoring).
func MetricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)

		// The route is resolved up front: a label is the route pattern, never
		// the raw path, which would carry ids (unbounded series) and the
		// tokens of share links into /metrics. No route: "unmatched".
		route, _ := requestRoute(r)
		if route == "" {
			route = "unmatched"
		}
		httpInflight.WithLabelValues(route, r.Method).Inc()
		defer httpInflight.WithLabelValues(route, r.Method).Dec()

		next.ServeHTTP(ww, r)

		path := route
		if routeCtx := chi.RouteContext(r.Context()); routeCtx != nil && routeCtx.RoutePattern() != "" {
			path = routeCtx.RoutePattern()
		}

		// A client that left mid-request is 499, never a 5xx: a browser leaving a
		// page must not move the error rate.
		status := strconv.Itoa(errors.ObservedStatus(r, ww.Status()))
		httpDuration.WithLabelValues(path, r.Method, status).Observe(time.Since(start).Seconds())
		httpRequests.WithLabelValues(path, r.Method, status).Inc()
	})
}

// MetricsHandler serves the Prometheus registry. With a token it answers only
// a request carrying "Authorization: Bearer <token>" (401 otherwise): the
// series name routes, error rates and the process' internals.
func MetricsHandler(token string) http.Handler {
	h := promhttp.Handler()
	if token == "" {
		return h
	}
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}
