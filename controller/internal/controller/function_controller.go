package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
)

const (
	functionFinalizer    = "fn.kube-fn.io/finalizer"
	annotationSpecHash   = "fn.kube-fn.io/spec-hash"
	labelFunctionName    = "fn.kube-fn.io/function"
	labelRevisionName    = "fn.kube-fn.io/revision"
	labelManagedBy       = "app.kubernetes.io/managed-by"
	managedByValue       = "kube-fn"
)

// FunctionReconciler reconciles Function CRs.
type FunctionReconciler struct {
	client.Client
	Scheme        *runtime.Scheme
	Recorder      record.EventRecorder
	ClusterDomain string // e.g. "cluster.local" or "localhost" for local dev
}

// +kubebuilder:rbac:groups=fn.kube-fn.io,resources=functions,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=fn.kube-fn.io,resources=functions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=fn.kube-fn.io,resources=functions/finalizers,verbs=update
// +kubebuilder:rbac:groups=fn.kube-fn.io,resources=revisions,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=ingresses,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=events,verbs=create;patch

func (r *FunctionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logr.FromContextOrDiscard(ctx).WithValues("function", req.Name, "namespace", req.Namespace)

	fn := &fnv1alpha1.Function{}
	if err := r.Get(ctx, req.NamespacedName, fn); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	// Handle deletion
	if !fn.DeletionTimestamp.IsZero() {
		return r.handleDeletion(ctx, log, fn)
	}

	// Add finalizer
	if !controllerutil.ContainsFinalizer(fn, functionFinalizer) {
		controllerutil.AddFinalizer(fn, functionFinalizer)
		if err := r.Update(ctx, fn); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{Requeue: true}, nil
	}

	// Compute spec hash to detect changes
	specHash, err := hashSpec(fn.Spec)
	if err != nil {
		return ctrl.Result{}, err
	}

	// Create a new Revision only when the spec actually changed.
	// We check the annotation only (not Status.CurrentRevision) because the
	// annotation is saved by r.Update before Status is saved by r.Status().Update,
	// and a reconcile triggered between those two writes would see CurrentRevision==""
	// and create a spurious revision without this guard.
	if fn.Annotations[annotationSpecHash] != specHash {
		if err := r.reconcileRevision(ctx, log, fn, specHash); err != nil {
			r.Recorder.Eventf(fn, corev1.EventTypeWarning, "RevisionFailed",
				"Failed to create revision: %v", err)
			return ctrl.Result{RequeueAfter: 10 * time.Second}, err
		}
	} else {
		// Annotation matches — verify that CurrentRevision actually points to the
		// revision with this hash. If not (Status().Update failed earlier), recover.
		needsRecovery := fn.Status.CurrentRevision == ""
		if !needsRecovery {
			curRev := &fnv1alpha1.Revision{}
			if err := r.Get(ctx, types.NamespacedName{Name: fn.Status.CurrentRevision, Namespace: fn.Namespace}, curRev); err != nil || curRev.Annotations[annotationSpecHash] != specHash {
				needsRecovery = true
			}
		}
		if needsRecovery {
			revList := &fnv1alpha1.RevisionList{}
			if err := r.List(ctx, revList, client.InNamespace(fn.Namespace),
				client.MatchingLabels{labelFunctionName: fn.Name}); err == nil {
				for _, rev := range revList.Items {
					if rev.Annotations[annotationSpecHash] == specHash {
						fn.Status.CurrentRevision = rev.Name
						if serr := r.Status().Update(ctx, fn); serr != nil {
							log.Error(serr, "recovering CurrentRevision in status")
						}
						break
					}
				}
			}
		}
	}

	// Reconcile top-level Service (routes to current revision's pods)
	if err := r.reconcileService(ctx, log, fn); err != nil {
		log.Error(err, "reconciling service")
		return ctrl.Result{RequeueAfter: 15 * time.Second}, nil
	}

	// Reconcile routing (Service + Ingress)
	if err := r.reconcileIngress(ctx, log, fn); err != nil {
		log.Error(err, "reconciling ingress")
		return ctrl.Result{RequeueAfter: 15 * time.Second}, nil
	}

	// Prune old revisions beyond history limit
	if err := r.pruneRevisions(ctx, log, fn); err != nil {
		log.Error(err, "pruning revisions")
	}

	// Update status
	if err := r.updateStatus(ctx, log, fn); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

func (r *FunctionReconciler) handleDeletion(ctx context.Context, log logr.Logger, fn *fnv1alpha1.Function) (ctrl.Result, error) {
	log.Info("deleting function and owned resources")

	// Delete all Revisions owned by this Function
	revList := &fnv1alpha1.RevisionList{}
	if err := r.List(ctx, revList, client.InNamespace(fn.Namespace),
		client.MatchingLabels{labelFunctionName: fn.Name}); err != nil {
		return ctrl.Result{}, err
	}
	for i := range revList.Items {
		if err := r.Delete(ctx, &revList.Items[i]); client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, err
		}
	}

	// Delete Triggers
	trigList := &fnv1alpha1.TriggerList{}
	if err := r.List(ctx, trigList, client.InNamespace(fn.Namespace),
		client.MatchingLabels{labelFunctionName: fn.Name}); err != nil {
		return ctrl.Result{}, err
	}
	for i := range trigList.Items {
		if err := r.Delete(ctx, &trigList.Items[i]); client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, err
		}
	}

	// Delete top-level Service
	svc := &corev1.Service{}
	if err := r.Get(ctx, types.NamespacedName{Name: fn.Name, Namespace: fn.Namespace}, svc); err == nil {
		if err := r.Delete(ctx, svc); client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, err
		}
	}

	// Delete Ingress
	ing := &networkingv1.Ingress{}
	if err := r.Get(ctx, types.NamespacedName{Name: fn.Name, Namespace: fn.Namespace}, ing); err == nil {
		if err := r.Delete(ctx, ing); client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, err
		}
	}

	controllerutil.RemoveFinalizer(fn, functionFinalizer)
	return ctrl.Result{}, r.Update(ctx, fn)
}

func (r *FunctionReconciler) reconcileRevision(ctx context.Context, log logr.Logger, fn *fnv1alpha1.Function, specHash string) error {
	// Determine next revision number
	revList := &fnv1alpha1.RevisionList{}
	if err := r.List(ctx, revList, client.InNamespace(fn.Namespace),
		client.MatchingLabels{labelFunctionName: fn.Name}); err != nil {
		return err
	}

	var nextNum int64 = 1
	for _, rev := range revList.Items {
		if rev.Spec.RevisionNumber >= nextNum {
			nextNum = rev.Spec.RevisionNumber + 1
		}
	}

	revName := fmt.Sprintf("%s-%05d", fn.Name, nextNum)
	rev := &fnv1alpha1.Revision{
		ObjectMeta: metav1.ObjectMeta{
			Name:      revName,
			Namespace: fn.Namespace,
			Labels: map[string]string{
				labelFunctionName: fn.Name,
				labelManagedBy:    managedByValue,
			},
			Annotations: map[string]string{
				annotationSpecHash: specHash,
			},
		},
		Spec: fnv1alpha1.RevisionSpec{
			FunctionRef:    fn.Name,
			Image:          fn.Spec.Image,
			Config:         fn.Spec,
			TrafficWeight:  100,
			RevisionNumber: nextNum,
		},
	}

	// Handle traffic split for canary
	if len(fn.Spec.Traffic) > 0 {
		rev.Spec.TrafficWeight = 0
		for _, t := range fn.Spec.Traffic {
			if t.RevisionName == revName {
				rev.Spec.TrafficWeight = t.Weight
			}
		}
	}

	if err := controllerutil.SetControllerReference(fn, rev, r.Scheme); err != nil {
		return err
	}

	if err := r.Create(ctx, rev); err != nil {
		return fmt.Errorf("creating revision %s: %w", revName, err)
	}

	log.Info("created revision", "revision", revName)
	r.Recorder.Eventf(fn, corev1.EventTypeNormal, "RevisionCreated",
		"Created revision %s", revName)

	// Update function annotation and status
	if fn.Annotations == nil {
		fn.Annotations = make(map[string]string)
	}
	fn.Annotations[annotationSpecHash] = specHash

	previous := fn.Status.CurrentRevision
	fn.Status.PreviousRevision = previous
	fn.Status.CurrentRevision = revName
	now := metav1.Now()
	fn.Status.LastDeployedAt = &now

	if err := r.Update(ctx, fn); err != nil {
		return err
	}
	return r.Status().Update(ctx, fn)
}

func (r *FunctionReconciler) reconcileService(ctx context.Context, log logr.Logger, fn *fnv1alpha1.Function) error {
	currentRev := fn.Status.CurrentRevision
	if currentRev == "" {
		return nil
	}

	desired := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fn.Name,
			Namespace: fn.Namespace,
			Labels: map[string]string{
				labelFunctionName: fn.Name,
				labelManagedBy:    managedByValue,
			},
		},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{
				labelRevisionName: currentRev,
			},
			Ports: []corev1.ServicePort{
				{Name: "http", Port: 80, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(8080)},
			},
		},
	}
	if err := controllerutil.SetControllerReference(fn, desired, r.Scheme); err != nil {
		return err
	}

	existing := &corev1.Service{}
	err := r.Get(ctx, types.NamespacedName{Name: fn.Name, Namespace: fn.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		log.Info("creating function service", "revision", currentRev)
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	existing.Spec.Selector = desired.Spec.Selector
	existing.Spec.Ports = desired.Spec.Ports
	return r.Update(ctx, existing)
}

func (r *FunctionReconciler) reconcileIngress(ctx context.Context, log logr.Logger, fn *fnv1alpha1.Function) error {
	clusterDomain := r.ClusterDomain
	if clusterDomain == "" {
		clusterDomain = "cluster.local"
	}
	host := fmt.Sprintf("%s.%s.fn.%s", fn.Name, fn.Namespace, clusterDomain)

	pathType := networkingv1.PathTypePrefix
	desired := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fn.Name,
			Namespace: fn.Namespace,
			Labels: map[string]string{
				labelFunctionName: fn.Name,
				labelManagedBy:    managedByValue,
			},
			Annotations: map[string]string{
				"cert-manager.io/cluster-issuer":                  "letsencrypt-prod",
				"nginx.ingress.kubernetes.io/proxy-read-timeout":  "300",
				"nginx.ingress.kubernetes.io/proxy-send-timeout":  "300",
				"nginx.ingress.kubernetes.io/ssl-redirect":         "false",
				"nginx.ingress.kubernetes.io/force-ssl-redirect":   "false",
			},
		},
		Spec: networkingv1.IngressSpec{
			IngressClassName: strPtr("nginx"),
			TLS: []networkingv1.IngressTLS{
				{
					Hosts:      []string{host},
					SecretName: fn.Name + "-tls",
				},
			},
			Rules: []networkingv1.IngressRule{
				{
					Host: host,
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: &networkingv1.HTTPIngressRuleValue{
							Paths: []networkingv1.HTTPIngressPath{
								{
									Path:     "/",
									PathType: &pathType,
									Backend: networkingv1.IngressBackend{
										Service: &networkingv1.IngressServiceBackend{
											Name: fn.Name,
											Port: networkingv1.ServiceBackendPort{Number: 80},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	if err := controllerutil.SetControllerReference(fn, desired, r.Scheme); err != nil {
		return err
	}

	existing := &networkingv1.Ingress{}
	err := r.Get(ctx, types.NamespacedName{Name: fn.Name, Namespace: fn.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		log.Info("creating ingress", "host", host)
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}

	existing.Spec = desired.Spec
	existing.Annotations = desired.Annotations
	return r.Update(ctx, existing)
}

func (r *FunctionReconciler) pruneRevisions(ctx context.Context, log logr.Logger, fn *fnv1alpha1.Function) error {
	limit := fn.Spec.RevisionHistoryLimit
	if limit <= 0 {
		limit = 10
	}

	revList := &fnv1alpha1.RevisionList{}
	if err := r.List(ctx, revList, client.InNamespace(fn.Namespace),
		client.MatchingLabels{labelFunctionName: fn.Name}); err != nil {
		return err
	}

	// Sort ascending by revision number
	sort.Slice(revList.Items, func(i, j int) bool {
		return revList.Items[i].Spec.RevisionNumber < revList.Items[j].Spec.RevisionNumber
	})

	// Keep only revisions with non-zero traffic or the current/previous revision
	keep := map[string]bool{
		fn.Status.CurrentRevision:  true,
		fn.Status.PreviousRevision: true,
	}

	deletable := []fnv1alpha1.Revision{}
	for _, rev := range revList.Items {
		if !keep[rev.Name] && rev.Spec.TrafficWeight == 0 {
			deletable = append(deletable, rev)
		}
	}

	excess := len(revList.Items) - int(limit)
	for i := 0; i < excess && i < len(deletable); i++ {
		rev := deletable[i]
		log.Info("pruning old revision", "revision", rev.Name)
		if err := r.Delete(ctx, &rev); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}

func (r *FunctionReconciler) updateStatus(ctx context.Context, log logr.Logger, fn *fnv1alpha1.Function) error {
	patch := client.MergeFrom(fn.DeepCopy())

	// Count ready replicas across all active revisions
	var totalReady int32
	revList := &fnv1alpha1.RevisionList{}
	if err := r.List(ctx, revList, client.InNamespace(fn.Namespace),
		client.MatchingLabels{labelFunctionName: fn.Name}); err == nil {
		for _, rev := range revList.Items {
			if rev.Name == fn.Status.CurrentRevision {
				totalReady = rev.Status.ReadyReplicas
			}
		}
	}
	fn.Status.ReadyReplicas = totalReady

	// Set Ready condition
	readyStatus := metav1.ConditionFalse
	reason := "Deploying"
	message := "Function is being deployed"
	if totalReady > 0 || fn.Spec.Scaling.MinReplicas == 0 {
		readyStatus = metav1.ConditionTrue
		reason = "Ready"
		message = "Function is ready to serve traffic"
	}

	setCondition(&fn.Status.Conditions, metav1.Condition{
		Type:               fnv1alpha1.FunctionReady,
		Status:             readyStatus,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: fn.Generation,
	})

	fn.Status.ObservedGeneration = fn.Generation

	return r.Status().Patch(ctx, fn, patch)
}

// SetupWithManager registers the FunctionReconciler with the manager.
func (r *FunctionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&fnv1alpha1.Function{}).
		Owns(&fnv1alpha1.Revision{}).
		Owns(&networkingv1.Ingress{}, builder.WithPredicates(predicate.ResourceVersionChangedPredicate{})).
		Watches(
			&appsv1.Deployment{},
			handler.EnqueueRequestForOwner(mgr.GetScheme(), mgr.GetRESTMapper(),
				&fnv1alpha1.Revision{}, handler.OnlyControllerOwner()),
		).
		Complete(r)
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func hashSpec(spec fnv1alpha1.FunctionSpec) (string, error) {
	data, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))[:16], nil
}

func setCondition(conditions *[]metav1.Condition, c metav1.Condition) {
	c.LastTransitionTime = metav1.Now()
	for i, existing := range *conditions {
		if existing.Type == c.Type {
			if existing.Status == c.Status {
				c.LastTransitionTime = existing.LastTransitionTime
			}
			(*conditions)[i] = c
			return
		}
	}
	*conditions = append(*conditions, c)
}

func strPtr(s string) *string { return &s }
