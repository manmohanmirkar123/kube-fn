package router

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.uber.org/zap"

	"github.com/manmohanmirkar123/kube-fn/gateway/internal/auth"
	k8sclient "github.com/manmohanmirkar123/kube-fn/gateway/internal/k8s"
	"github.com/manmohanmirkar123/kube-fn/gateway/internal/proxy"
	"github.com/manmohanmirkar123/kube-fn/internal/builder"
)

var (
	requestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "fn_gateway_requests_total",
		Help: "Total number of requests processed by the gateway",
	}, []string{"method", "path", "status"})

	requestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "fn_gateway_request_duration_seconds",
		Help:    "Request latency in seconds",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
	}, []string{"method", "path"})
)

func init() {
	prometheus.MustRegister(requestsTotal, requestDuration)
}

type buildRecord struct {
	mu           sync.Mutex
	functionName string
	namespace    string
	runtime      string
	handler      string
	phase        string
	imageURI     string
	message      string
	startedAt    time.Time
	completedAt  time.Time
}

type mux struct {
	k8s              *k8sclient.Client
	authProvider     *auth.Provider
	log              *zap.Logger
	clusterDomain    string
	fnProxy          *proxy.FunctionProxy
	registryPushHost string // e.g. kind-registry:5000
	registryPullHost string // e.g. localhost:5001
	buildNamespace   string
	defaultNamespace string
	builds           sync.Map // buildID -> *buildRecord
}

// New returns the root HTTP handler.
func New(k8s *k8sclient.Client, authProvider *auth.Provider, log *zap.Logger, clusterDomain, registryPushHost, registryPullHost, buildNamespace, defaultNamespace, kedaInterceptorURL string) http.Handler {
	m := &mux{
		k8s:              k8s,
		authProvider:     authProvider,
		log:              log,
		clusterDomain:    clusterDomain,
		fnProxy:          proxy.New(k8s, log, kedaInterceptorURL),
		registryPushHost: registryPushHost,
		registryPullHost: registryPullHost,
		buildNamespace:   buildNamespace,
		defaultNamespace: defaultNamespace,
	}
	return m.routes()
}

func (m *mux) routes() http.Handler {
	mux := http.NewServeMux()

	// Health/readiness — no auth
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "ok")
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "ok")
	})
	mux.Handle("/metrics", promhttp.Handler())

	// API v1 — with auth middleware
	api := http.NewServeMux()
	api.HandleFunc("/v1/namespaces/{namespace}/functions", m.handleFunctions)
	api.HandleFunc("/v1/namespaces/{namespace}/functions/{name}", m.handleFunction)
	api.HandleFunc("/v1/namespaces/{namespace}/functions/{name}/logs", m.handleLogs)
	api.HandleFunc("/v1/namespaces/{namespace}/functions/{name}/events", m.handleEvents)
	api.HandleFunc("/v1/namespaces/{namespace}/functions/{name}/status", m.handleStatus)
	api.HandleFunc("/v1/namespaces/{namespace}/functions/{name}/scale", m.handleScale)
	api.HandleFunc("/v1/namespaces/{namespace}/functions/{name}/rollback", m.handleRollback)
	api.HandleFunc("/v1/namespaces/{namespace}/functions/{name}/revisions", m.handleRevisions)
	api.HandleFunc("/v1/builds", m.handleBuilds)
	api.HandleFunc("/v1/builds/{id}", m.handleBuild)
	api.HandleFunc("/v1/builds/{id}/logs", m.handleBuildLogs)
	api.HandleFunc("/v1/builds/{id}/source", m.handleBuildSource)

	// Chain: request-id → logging → metrics → auth → api
	var handler http.Handler = api
	handler = m.authProvider.Middleware(handler)
	handler = m.metricsMiddleware(handler)
	handler = m.loggingMiddleware(handler)
	handler = m.requestIDMiddleware(handler)
	handler = m.recoveryMiddleware(handler)

	mux.Handle("/v1/", handler)

	// Function proxy — /<fnname>[/...] or /<namespace>/<fnname>[/...]
	mux.HandleFunc("/", m.handleFunctionProxy)

	return mux
}

func (m *mux) handleFunctionProxy(w http.ResponseWriter, r *http.Request) {
	// strip leading slash and split into at most 2 segments
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}

	var fnName, namespace string
	if len(parts) >= 2 && !isReservedSegment(parts[0]) && !isReservedSegment(parts[1]) {
		// /<namespace>/<fnname>[/...]
		namespace = parts[0]
		fnName = parts[1]
		// rewrite path to strip the namespace prefix
		r2 := r.Clone(r.Context())
		suffix := ""
		if len(parts) == 3 {
			suffix = "/" + parts[2]
		}
		r2.URL.Path = "/" + fnName + suffix
		r = r2
	} else {
		fnName = parts[0]
		namespace = m.defaultNamespace
		if namespace == "" {
			namespace = "default"
		}
	}

	m.fnProxy.ServeHTTP(w, r, fnName, namespace)
}

// ─── Middleware ────────────────────────────────────────────────────────────────

func (m *mux) requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := r.Header.Get("X-Request-ID")
		if reqID == "" {
			reqID = uuid.New().String()
		}
		w.Header().Set("X-Request-ID", reqID)
		next.ServeHTTP(w, r)
	})
}

func (m *mux) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		m.log.Info("request",
			zap.String("method", r.Method),
			zap.String("path", r.URL.Path),
			zap.Int("status", rw.status),
			zap.Duration("latency", time.Since(start)),
			zap.String("request_id", w.Header().Get("X-Request-ID")),
		)
	})
}

func (m *mux) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
		path := sanitizePath(r.URL.Path)
		next.ServeHTTP(rw, r)
		requestsTotal.WithLabelValues(r.Method, path, fmt.Sprintf("%d", rw.status)).Inc()
		requestDuration.WithLabelValues(r.Method, path).Observe(time.Since(start).Seconds())
	})
}

func (m *mux) recoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				m.log.Error("panic recovered", zap.Any("panic", rec))
				jsonError(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ─── Handlers ─────────────────────────────────────────────────────────────────

func (m *mux) handleFunctions(w http.ResponseWriter, r *http.Request) {
	ns := pathSegment(r.URL.Path, "namespaces", 1)
	switch r.Method {
	case http.MethodGet:
		fns, err := m.k8s.ListFunctions(r.Context(), ns)
		if err != nil {
			jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, fns)
	case http.MethodPost:
		var req k8sclient.CreateFunctionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "invalid request body", http.StatusBadRequest)
			return
		}
		req.Namespace = ns
		fn, err := m.k8s.CreateFunction(r.Context(), req)
		if err != nil {
			jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
		jsonOK(w, fn)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (m *mux) handleFunction(w http.ResponseWriter, r *http.Request) {
	ns := pathSegment(r.URL.Path, "namespaces", 1)
	name := pathSegment(r.URL.Path, "functions", 1)
	switch r.Method {
	case http.MethodGet:
		fn, err := m.k8s.GetFunction(r.Context(), name, ns)
		if err != nil {
			jsonError(w, err.Error(), http.StatusNotFound)
			return
		}
		jsonOK(w, fn)
	case http.MethodPut:
		var req k8sclient.CreateFunctionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "invalid request body", http.StatusBadRequest)
			return
		}
		fn, err := m.k8s.UpdateFunction(r.Context(), name, ns, req)
		if err != nil {
			jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, fn)
	case http.MethodDelete:
		if err := m.k8s.DeleteFunction(r.Context(), name, ns); err != nil {
			jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (m *mux) handleLogs(w http.ResponseWriter, r *http.Request) {
	ns := pathSegment(r.URL.Path, "namespaces", 1)
	name := pathSegment(r.URL.Path, "functions", 1)

	opts := k8sclient.LogOptions{
		TailLines:  100,
		Follow:     r.URL.Query().Get("follow") == "true",
		Timestamps: r.URL.Query().Get("timestamps") == "true",
	}

	rc, err := m.k8s.StreamPodLogs(r.Context(), name, ns, opts)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rc.Close()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)

	buf := make([]byte, 32*1024)
	for {
		n, err := rc.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func (m *mux) handleEvents(w http.ResponseWriter, r *http.Request) {
	ns := pathSegment(r.URL.Path, "namespaces", 1)
	name := pathSegment(r.URL.Path, "functions", 1)
	events, err := m.k8s.ListPodEvents(r.Context(), name, ns)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, events)
}

func (m *mux) handleStatus(w http.ResponseWriter, r *http.Request) {
	ns := pathSegment(r.URL.Path, "namespaces", 1)
	name := pathSegment(r.URL.Path, "functions", 1)
	fn, err := m.k8s.GetFunction(r.Context(), name, ns)
	if err != nil {
		jsonError(w, err.Error(), http.StatusNotFound)
		return
	}
	jsonOK(w, fn)
}

func (m *mux) handleScale(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ns := pathSegment(r.URL.Path, "namespaces", 1)
	name := pathSegment(r.URL.Path, "functions", 1)

	var req struct {
		MinReplicas int32 `json:"minReplicas"`
		MaxReplicas int32 `json:"maxReplicas"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	if err := m.k8s.ScaleFunction(r.Context(), name, ns, req.MinReplicas, req.MaxReplicas); err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *mux) handleRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ns := pathSegment(r.URL.Path, "namespaces", 1)
	name := pathSegment(r.URL.Path, "functions", 1)

	var req struct {
		RevisionName string `json:"revisionName"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}

	fn, err := m.k8s.RollbackFunction(r.Context(), name, ns, req.RevisionName)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, fn)
}

func (m *mux) handleRevisions(w http.ResponseWriter, r *http.Request) {
	ns := pathSegment(r.URL.Path, "namespaces", 1)
	name := pathSegment(r.URL.Path, "functions", 1)
	revs, err := m.k8s.ListRevisions(r.Context(), name, ns)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, revs)
}

func (m *mux) handleBuilds(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		FunctionName string            `json:"functionName"`
		Namespace    string            `json:"namespace"`
		Runtime      string            `json:"runtime"`
		Handler      string            `json:"handler"`
		Builder      string            `json:"builder"`
		BuildArgs    map[string]string `json:"buildArgs,omitempty"`
		NoCache      bool              `json:"noCache"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Namespace == "" {
		req.Namespace = m.buildNamespace
	}

	buildID := req.FunctionName + "-" + uuid.New().String()[:8]
	rec := &buildRecord{
		functionName: req.FunctionName,
		namespace:    req.Namespace,
		runtime:      req.Runtime,
		handler:      req.Handler,
		phase:        "Pending",
		startedAt:    time.Now(),
	}
	m.builds.Store(buildID, rec)

	w.WriteHeader(http.StatusCreated)
	jsonOK(w, map[string]interface{}{
		"id":        buildID,
		"phase":     rec.phase,
		"startedAt": rec.startedAt,
	})
}

func (m *mux) handleBuild(w http.ResponseWriter, r *http.Request) {
	buildID := pathSegment(r.URL.Path, "builds", 1)
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	// Check live Job status first, fall back to in-memory record.
	phase, _, msg, err := m.k8s.GetJobStatus(r.Context(), buildID, m.buildNamespace)
	if err == nil {
		v, _ := m.builds.Load(buildID)
		var pullURI string
		if v != nil {
			rec := v.(*buildRecord)
			rec.mu.Lock()
			rec.phase = phase
			pullURI = rec.imageURI // already set to the pull-host URI on source upload
			rec.mu.Unlock()
		}
		jsonOK(w, map[string]interface{}{
			"id":       buildID,
			"phase":    phase,
			"imageURI": pullURI,
			"message":  msg,
		})
		return
	}

	v, ok := m.builds.Load(buildID)
	if !ok {
		jsonError(w, "build not found", http.StatusNotFound)
		return
	}
	rec := v.(*buildRecord)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	jsonOK(w, map[string]interface{}{
		"id":          buildID,
		"phase":       rec.phase,
		"imageURI":    rec.imageURI,
		"message":     rec.message,
		"startedAt":   rec.startedAt,
		"completedAt": rec.completedAt,
	})
}

func (m *mux) handleBuildLogs(w http.ResponseWriter, r *http.Request) {
	buildID := pathSegment(r.URL.Path, "builds", 1)
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	rc, err := m.k8s.StreamBuildJobLogs(r.Context(), buildID, m.buildNamespace)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rc.Close()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)

	buf := make([]byte, 32*1024)
	for {
		n, err := rc.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func (m *mux) handleBuildSource(w http.ResponseWriter, r *http.Request) {
	buildID := pathSegment(r.URL.Path, "builds", 1)
	if r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	v, ok := m.builds.Load(buildID)
	if !ok {
		jsonError(w, "build not found", http.StatusNotFound)
		return
	}
	rec := v.(*buildRecord)

	tarball, err := io.ReadAll(r.Body)
	if err != nil {
		jsonError(w, "reading source: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Respond immediately — source was received. All heavy I/O runs async.
	w.WriteHeader(http.StatusNoContent)

	go func() {
		ctx := context.Background()

		// Use runtime/handler from the build request; fall back to the Function CR.
		runtime := rec.runtime
		handler := rec.handler
		if runtime == "" || handler == "" {
			fn, err := m.k8s.GetFunction(ctx, rec.functionName, rec.namespace)
			if err == nil {
				if runtime == "" {
					runtime = fn.Runtime
				}
				if handler == "" {
					handler = fn.Handler
				}
			}
		}
		if runtime == "" {
			runtime = "python3.11"
		}
		if handler == "" {
			handler = "app.handler"
		}

		dockerfile, err := builder.RuntimeTemplate(runtime, handler, 8080)
		if err != nil {
			m.log.Error("generating Dockerfile", zap.String("buildID", buildID), zap.Error(err))
			rec.mu.Lock()
			rec.phase = "Failed"
			rec.message = err.Error()
			rec.completedAt = time.Now()
			rec.mu.Unlock()
			return
		}

		if err := m.k8s.StoreBuildSource(ctx, buildID, m.buildNamespace, dockerfile, tarball); err != nil {
			m.log.Error("storing source", zap.String("buildID", buildID), zap.Error(err))
			rec.mu.Lock()
			rec.phase = "Failed"
			rec.message = err.Error()
			rec.completedAt = time.Now()
			rec.mu.Unlock()
			return
		}

		image := fmt.Sprintf("%s/%s:%s", m.registryPushHost, rec.functionName, buildID[:8])
		imageURI := fmt.Sprintf("%s/%s:%s", m.registryPullHost, rec.functionName, buildID[:8])

		rec.mu.Lock()
		rec.phase = "Building"
		rec.imageURI = imageURI
		rec.mu.Unlock()

		if err := m.k8s.CreateKanikoJob(ctx, buildID, m.buildNamespace, rec.functionName, image, m.registryPushHost, true); err != nil {
			m.log.Error("creating build job", zap.String("buildID", buildID), zap.Error(err))
			rec.mu.Lock()
			rec.phase = "Failed"
			rec.message = err.Error()
			rec.completedAt = time.Now()
			rec.mu.Unlock()
		}
	}()
}

// ─── Helpers ──────────────────────────────────────────────────────────────────

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(status int) {
	rw.status = status
	rw.ResponseWriter.WriteHeader(status)
}

func jsonOK(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func jsonError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"code":    code,
		"message": msg,
	})
}

// pathSegment returns the segment after the named key in the URL path.
// e.g. pathSegment("/v1/namespaces/default/functions/foo", "namespaces", 1) → "default"
func pathSegment(path, key string, offset int) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if p == key && i+offset < len(parts) {
			return parts[i+offset]
		}
	}
	return ""
}

func sanitizePath(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if i > 0 && len(p) > 0 && !isKeyword(parts[i-1]) {
			parts[i] = ":param"
		}
	}
	return strings.Join(parts, "/")
}

var keywords = map[string]bool{
	"v1": true, "namespaces": true, "functions": true, "builds": true,
	"logs": true, "events": true, "status": true, "scale": true,
	"rollback": true, "revisions": true, "source": true,
}

func isKeyword(s string) bool { return keywords[s] }

func isReservedSegment(s string) bool { return keywords[s] || s == "healthz" || s == "readyz" || s == "metrics" }
