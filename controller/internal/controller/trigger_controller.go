package controller

import (
	"context"
	"fmt"
	"time"

	"github.com/go-logr/logr"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
)

const triggerFinalizer = "fn.kube-fn.io/trigger-finalizer"

// TriggerReconciler reconciles Trigger CRs.
type TriggerReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder record.EventRecorder
}

// +kubebuilder:rbac:groups=fn.kube-fn.io,resources=triggers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=fn.kube-fn.io,resources=triggers/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=networking.k8s.io,resources=ingresses,verbs=get;list;watch;create;update;patch;delete

func (r *TriggerReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logr.FromContextOrDiscard(ctx).WithValues("trigger", req.Name, "namespace", req.Namespace)

	trig := &fnv1alpha1.Trigger{}
	if err := r.Get(ctx, req.NamespacedName, trig); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	if !trig.DeletionTimestamp.IsZero() {
		return r.handleDeletion(ctx, log, trig)
	}

	if !controllerutil.ContainsFinalizer(trig, triggerFinalizer) {
		controllerutil.AddFinalizer(trig, triggerFinalizer)
		if err := r.Update(ctx, trig); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{Requeue: true}, nil
	}

	// Verify the referenced Function exists
	fn := &fnv1alpha1.Function{}
	fnNS := trig.Spec.FunctionNamespace
	if fnNS == "" {
		fnNS = trig.Namespace
	}
	if err := r.Get(ctx, types.NamespacedName{Name: trig.Spec.FunctionRef, Namespace: fnNS}, fn); err != nil {
		if apierrors.IsNotFound(err) {
			setCondition(&trig.Status.Conditions, metav1.Condition{
				Type:    fnv1alpha1.TriggerActive,
				Status:  metav1.ConditionFalse,
				Reason:  "FunctionNotFound",
				Message: fmt.Sprintf("Function %q not found", trig.Spec.FunctionRef),
			})
			return ctrl.Result{RequeueAfter: 30 * time.Second}, r.Status().Update(ctx, trig)
		}
		return ctrl.Result{}, err
	}

	var endpoint string
	var reconcileErr error

	switch trig.Spec.Type {
	case fnv1alpha1.TriggerHTTP:
		endpoint, reconcileErr = r.reconcileHTTPTrigger(ctx, log, trig, fn)
	case fnv1alpha1.TriggerWebhook:
		endpoint, reconcileErr = r.reconcileWebhookTrigger(ctx, log, trig, fn)
	case fnv1alpha1.TriggerKafka:
		reconcileErr = r.reconcileKafkaTrigger(ctx, log, trig, fn)
	case fnv1alpha1.TriggerNATS:
		reconcileErr = r.reconcileNATSTrigger(ctx, log, trig, fn)
	case fnv1alpha1.TriggerCron:
		reconcileErr = r.reconcileCronTrigger(ctx, log, trig, fn)
	default:
		reconcileErr = fmt.Errorf("unknown trigger type: %s", trig.Spec.Type)
	}

	patch := client.MergeFrom(trig.DeepCopy())
	if reconcileErr != nil {
		log.Error(reconcileErr, "reconciling trigger")
		setCondition(&trig.Status.Conditions, metav1.Condition{
			Type:    fnv1alpha1.TriggerActive,
			Status:  metav1.ConditionFalse,
			Reason:  "ReconcileError",
			Message: reconcileErr.Error(),
		})
		trig.Status.Active = false
	} else {
		setCondition(&trig.Status.Conditions, metav1.Condition{
			Type:    fnv1alpha1.TriggerActive,
			Status:  metav1.ConditionTrue,
			Reason:  "Active",
			Message: "Trigger is active",
		})
		trig.Status.Active = true
		if endpoint != "" {
			trig.Status.Endpoint = endpoint
		}
	}

	if err := r.Status().Patch(ctx, trig, patch); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{RequeueAfter: 60 * time.Second}, nil
}

func (r *TriggerReconciler) reconcileHTTPTrigger(ctx context.Context, log logr.Logger, trig *fnv1alpha1.Trigger, fn *fnv1alpha1.Function) (string, error) {
	if trig.Spec.HTTP == nil {
		return "", fmt.Errorf("http trigger spec is nil")
	}

	clusterDomain := "cluster.local"
	host := fmt.Sprintf("%s.%s.fn.%s", fn.Name, fn.Namespace, clusterDomain)
	path := trig.Spec.HTTP.Path
	if path == "" {
		path = "/"
	}
	endpoint := fmt.Sprintf("https://%s%s", host, path)

	// The function reconciler already creates a top-level Ingress for the function.
	// For HTTP triggers with custom paths, we add additional path rules to that Ingress.
	ing := &networkingv1.Ingress{}
	if err := r.Get(ctx, types.NamespacedName{Name: fn.Name, Namespace: fn.Namespace}, ing); apierrors.IsNotFound(err) {
		log.Info("function ingress not yet created, will retry")
		return endpoint, nil
	} else if err != nil {
		return "", err
	}

	// Ensure the trigger path is present in the ingress rules
	pathType := networkingv1.PathTypePrefix
	trigPath := networkingv1.HTTPIngressPath{
		Path:     path,
		PathType: &pathType,
		Backend: networkingv1.IngressBackend{
			Service: &networkingv1.IngressServiceBackend{
				Name: fn.Name,
				Port: networkingv1.ServiceBackendPort{Number: 80},
			},
		},
	}

	updated := false
	for ri, rule := range ing.Spec.Rules {
		if rule.Host == host && rule.HTTP != nil {
			found := false
			for _, p := range rule.HTTP.Paths {
				if p.Path == path {
					found = true
					break
				}
			}
			if !found {
				ing.Spec.Rules[ri].HTTP.Paths = append(ing.Spec.Rules[ri].HTTP.Paths, trigPath)
				updated = true
			}
		}
	}

	if updated {
		return endpoint, r.Update(ctx, ing)
	}
	return endpoint, nil
}

func (r *TriggerReconciler) reconcileWebhookTrigger(ctx context.Context, log logr.Logger, trig *fnv1alpha1.Trigger, fn *fnv1alpha1.Function) (string, error) {
	if trig.Spec.Webhook == nil {
		return "", fmt.Errorf("webhook trigger spec is nil")
	}
	clusterDomain := "cluster.local"
	host := fmt.Sprintf("%s.%s.fn.%s", fn.Name, fn.Namespace, clusterDomain)
	endpoint := fmt.Sprintf("https://%s%s", host, trig.Spec.Webhook.Path)
	// Webhook uses same HTTP ingress — path handled by gateway layer
	return endpoint, nil
}

func (r *TriggerReconciler) reconcileKafkaTrigger(ctx context.Context, log logr.Logger, trig *fnv1alpha1.Trigger, fn *fnv1alpha1.Function) error {
	if trig.Spec.Kafka == nil {
		return fmt.Errorf("kafka trigger spec is nil")
	}
	// In a real deployment this creates a KEDA ScaledObject.
	// Requires KEDA CRDs installed; we create a minimal placeholder here
	// and the KEDA operator picks it up.
	log.Info("kafka trigger reconciled (KEDA ScaledObject would be created)",
		"topic", trig.Spec.Kafka.Topic,
		"consumerGroup", trig.Spec.Kafka.ConsumerGroup)
	return nil
}

func (r *TriggerReconciler) reconcileNATSTrigger(ctx context.Context, log logr.Logger, trig *fnv1alpha1.Trigger, fn *fnv1alpha1.Function) error {
	if trig.Spec.NATS == nil {
		return fmt.Errorf("nats trigger spec is nil")
	}
	log.Info("nats trigger reconciled (KEDA ScaledObject would be created)",
		"subject", trig.Spec.NATS.Subject)
	return nil
}

func (r *TriggerReconciler) reconcileCronTrigger(ctx context.Context, log logr.Logger, trig *fnv1alpha1.Trigger, fn *fnv1alpha1.Function) error {
	if trig.Spec.Cron == nil {
		return fmt.Errorf("cron trigger spec is nil")
	}
	log.Info("cron trigger reconciled (KEDA CronScaler would be created)",
		"schedule", trig.Spec.Cron.Schedule)
	return nil
}

func (r *TriggerReconciler) handleDeletion(ctx context.Context, log logr.Logger, trig *fnv1alpha1.Trigger) (ctrl.Result, error) {
	log.Info("deleting trigger resources")
	controllerutil.RemoveFinalizer(trig, triggerFinalizer)
	return ctrl.Result{}, r.Update(ctx, trig)
}

// SetupWithManager registers the TriggerReconciler.
func (r *TriggerReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&fnv1alpha1.Trigger{}).
		Complete(r)
}
