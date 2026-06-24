package main

import (
	"flag"
	"os"

	"go.uber.org/zap/zapcore"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
	"github.com/manmohanmirkar123/kube-fn/controller/internal/controller"
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(fnv1alpha1.AddToScheme(scheme))
}

func main() {
	var (
		metricsAddr          string
		probeAddr            string
		enableLeaderElection bool
		watchNamespace       string
		logLevel             string
		clusterDomain        string
		kedaHTTPAddon        bool
	)

	flag.StringVar(&metricsAddr, "metrics-bind-address", ":8080", "Address for the metrics endpoint")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "Address for the health probe endpoint")
	flag.BoolVar(&enableLeaderElection, "leader-elect", true, "Enable leader election for HA deployments")
	flag.StringVar(&watchNamespace, "namespace", "", "Namespace to watch (empty = all namespaces)")
	flag.StringVar(&logLevel, "zap-log-level", "info", "Log level: debug, info, warn, error")
	flag.StringVar(&clusterDomain, "cluster-domain", "cluster.local", "Kubernetes cluster domain used for function ingress hostnames")
	flag.BoolVar(&kedaHTTPAddon, "keda-http-addon", false, "Enable KEDA HTTP add-on: creates HTTPScaledObjects instead of HPAs for request-count autoscaling and scale-to-zero")
	flag.Parse()

	level := zapcore.InfoLevel
	switch logLevel {
	case "debug":
		level = zapcore.DebugLevel
	case "warn":
		level = zapcore.WarnLevel
	case "error":
		level = zapcore.ErrorLevel
	}

	opts := zap.Options{
		Development: false,
		Level:       level,
		TimeEncoder: zapcore.ISO8601TimeEncoder,
	}
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme: scheme,
		Metrics: metricsserver.Options{
			BindAddress: metricsAddr,
		},
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "kube-fn-operator-leader",
	})
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	if err := (&controller.FunctionReconciler{
		Client:        mgr.GetClient(),
		Scheme:        mgr.GetScheme(),
		Recorder:      mgr.GetEventRecorderFor("function-controller"),
		ClusterDomain: clusterDomain,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create FunctionReconciler")
		os.Exit(1)
	}

	if err := (&controller.RevisionReconciler{
		Client:               mgr.GetClient(),
		Scheme:               mgr.GetScheme(),
		Recorder:             mgr.GetEventRecorderFor("revision-controller"),
		KEDAHTTPAddonEnabled: kedaHTTPAddon,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create RevisionReconciler")
		os.Exit(1)
	}

	if err := (&controller.TriggerReconciler{
		Client:   mgr.GetClient(),
		Scheme:   mgr.GetScheme(),
		Recorder: mgr.GetEventRecorderFor("trigger-controller"),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create TriggerReconciler")
		os.Exit(1)
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("starting kube-fn operator")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "operator exited with error")
		os.Exit(1)
	}
}
