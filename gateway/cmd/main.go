package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/manmohanmirkar123/kube-fn/gateway/internal/auth"
	k8sclient "github.com/manmohanmirkar123/kube-fn/gateway/internal/k8s"
	"github.com/manmohanmirkar123/kube-fn/gateway/internal/router"
)

func main() {
	var (
		port               int
		tlsPort            int
		tlsCert            string
		tlsKey             string
		authMode           string
		jwksURL            string
		namespace          string
		kubeconfig         string
		logLevel           string
		clusterDomain      string
		registryPushHost   string
		registryPullHost   string
		buildNamespace     string
		defaultNamespace   string
		kedaInterceptorURL string
	)

	flag.IntVar(&port, "port", 8080, "HTTP port (health checks and internal traffic)")
	flag.IntVar(&tlsPort, "tls-port", 8443, "HTTPS port")
	flag.StringVar(&tlsCert, "tls-cert", "", "Path to TLS certificate PEM file")
	flag.StringVar(&tlsKey, "tls-key", "", "Path to TLS private key PEM file")
	flag.StringVar(&authMode, "auth-mode", "none", "Authentication mode: jwt, oidc, none")
	flag.StringVar(&jwksURL, "jwks-url", "", "JWKS endpoint URL for JWT/OIDC verification")
	flag.StringVar(&namespace, "namespace", "", "Watch namespace (empty = all)")
	flag.StringVar(&kubeconfig, "kubeconfig", "", "Path to kubeconfig (default: in-cluster)")
	flag.StringVar(&logLevel, "log-level", "info", "Log level: debug, info, warn, error")
	flag.StringVar(&clusterDomain, "cluster-domain", "cluster.local", "Kubernetes cluster domain")
	flag.StringVar(&registryPushHost, "registry-push-host", "kind-registry:5000", "Registry host used by build Jobs to push images")
	flag.StringVar(&registryPullHost, "registry-pull-host", "localhost:5001", "Registry host embedded in the returned image URI for k8s image pulls")
	flag.StringVar(&buildNamespace, "build-namespace", "fn-system", "Namespace where build Jobs and ConfigMaps are created")
	flag.StringVar(&defaultNamespace, "default-namespace", "default", "Default namespace for function proxy requests")
	flag.StringVar(&kedaInterceptorURL, "keda-http-interceptor-url", "", "KEDA HTTP add-on interceptor URL (empty = route directly to function services)")
	flag.Parse()

	// Logger
	level := zap.NewAtomicLevel()
	switch logLevel {
	case "debug":
		level.SetLevel(zapcore.DebugLevel)
	case "warn":
		level.SetLevel(zapcore.WarnLevel)
	case "error":
		level.SetLevel(zapcore.ErrorLevel)
	default:
		level.SetLevel(zapcore.InfoLevel)
	}
	cfg := zap.NewProductionConfig()
	cfg.Level = level
	cfg.EncoderConfig.TimeKey = "ts"
	cfg.EncoderConfig.EncodeTime = zapcore.ISO8601TimeEncoder
	logger, err := cfg.Build()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize logger: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = logger.Sync() }()

	// Kubernetes client
	k8s, err := k8sclient.New(kubeconfig, namespace)
	if err != nil {
		logger.Fatal("failed to create kubernetes client", zap.Error(err))
	}

	// Auth provider
	authProvider := auth.New(authMode, jwksURL, logger)

	// Router
	mux := router.New(k8s, authProvider, logger, clusterDomain, registryPushHost, registryPullHost, buildNamespace, defaultNamespace, kedaInterceptorURL)

	// Plain HTTP server (health + non-TLS)
	plainServer := &http.Server{
		Addr:         fmt.Sprintf(":%d", port),
		Handler:      mux,
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 300 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	// TLS server
	var tlsServer *http.Server
	if tlsCert != "" && tlsKey != "" {
		tlsCfg := &tls.Config{
			MinVersion:               tls.VersionTLS12,
			PreferServerCipherSuites: true,
		}
		tlsServer = &http.Server{
			Addr:         fmt.Sprintf(":%d", tlsPort),
			Handler:      mux,
			TLSConfig:    tlsCfg,
			ReadTimeout:  60 * time.Second,
			WriteTimeout: 300 * time.Second,
			IdleTimeout:  120 * time.Second,
		}
	}

	// Start informers
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	k8s.Start(ctx)

	// Serve
	errCh := make(chan error, 2)
	go func() {
		logger.Info("starting HTTP server", zap.Int("port", port))
		if err := plainServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()
	if tlsServer != nil {
		go func() {
			logger.Info("starting HTTPS server", zap.Int("port", tlsPort))
			if err := tlsServer.ListenAndServeTLS(tlsCert, tlsKey); err != nil && err != http.ErrServerClosed {
				errCh <- err
			}
		}()
	}

	// Graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)

	select {
	case sig := <-sigCh:
		logger.Info("received signal, shutting down", zap.String("signal", sig.String()))
	case err := <-errCh:
		logger.Error("server error", zap.Error(err))
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()

	if err := plainServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("error shutting down HTTP server", zap.Error(err))
	}
	if tlsServer != nil {
		if err := tlsServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("error shutting down HTTPS server", zap.Error(err))
		}
	}

	logger.Info("gateway stopped")
}
