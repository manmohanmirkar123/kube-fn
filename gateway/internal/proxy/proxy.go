package proxy

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"time"

	"go.uber.org/zap"

	k8sclient "github.com/manmohanmirkar123/kube-fn/gateway/internal/k8s"
)

// FunctionProxy routes incoming HTTP requests to the correct function service.
type FunctionProxy struct {
	k8s              *k8sclient.Client
	log              *zap.Logger
	mu               sync.RWMutex
	endpoints        map[string]string // fnName/namespace → service URL
	coldStartTimeout time.Duration
	// interceptorURL is the KEDA HTTP add-on interceptor address. When non-empty,
	// all function traffic is sent there with a virtual Host header so the
	// interceptor can match HTTPScaledObjects and queue requests during scale-up.
	interceptorURL string
}

// New returns a FunctionProxy. interceptorURL should be the full URL of the
// KEDA HTTP add-on interceptor proxy (e.g.
// "http://keda-add-ons-http-interceptor-proxy.keda.svc.cluster.local:8080"),
// or empty to route directly to function services.
func New(k8s *k8sclient.Client, log *zap.Logger, interceptorURL string) *FunctionProxy {
	return &FunctionProxy{
		k8s:              k8s,
		log:              log,
		endpoints:        make(map[string]string),
		coldStartTimeout: 30 * time.Second,
		interceptorURL:   interceptorURL,
	}
}

// ServeHTTP proxies the request to the appropriate function service.
func (p *FunctionProxy) ServeHTTP(w http.ResponseWriter, r *http.Request, fnName, namespace string) {
	target, err := p.resolveEndpoint(fnName, namespace)
	if err != nil {
		p.log.Error("resolving endpoint", zap.Error(err), zap.String("function", fnName))
		http.Error(w, "function unavailable", http.StatusServiceUnavailable)
		return
	}

	targetURL, err := url.Parse(target)
	if err != nil {
		http.Error(w, "bad endpoint", http.StatusInternalServerError)
		return
	}

	// Build a virtualHost header that matches HTTPScaledObject.spec.hosts so the
	// KEDA interceptor can route and scale the correct function.
	virtualHost := fnName + "." + namespace

	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = targetURL.Scheme
			req.URL.Host = targetURL.Host
			if p.interceptorURL != "" {
				req.Host = virtualHost
			}
			req.Header.Set("X-Fn-Function-Name", fnName)
			req.Header.Set("X-Fn-Namespace", namespace)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			p.log.Error("proxy error", zap.Error(err), zap.String("function", fnName))
			http.Error(w, "upstream error", http.StatusBadGateway)
		},
	}

	proxy.ServeHTTP(w, r)
}

func (p *FunctionProxy) resolveEndpoint(fnName, namespace string) (string, error) {
	if p.interceptorURL != "" {
		return p.interceptorURL, nil
	}

	key := namespace + "/" + fnName

	p.mu.RLock()
	endpoint, ok := p.endpoints[key]
	p.mu.RUnlock()

	if ok {
		return endpoint, nil
	}

	// Build service URL: <name>.<namespace>.svc.cluster.local
	endpoint = fmt.Sprintf("http://%s.%s.svc.cluster.local:80", fnName, namespace)

	p.mu.Lock()
	p.endpoints[key] = endpoint
	p.mu.Unlock()

	return endpoint, nil
}

// InvalidateEndpoint removes a cached endpoint (e.g., after a rollback).
func (p *FunctionProxy) InvalidateEndpoint(fnName, namespace string) {
	p.mu.Lock()
	delete(p.endpoints, namespace+"/"+fnName)
	p.mu.Unlock()
}

