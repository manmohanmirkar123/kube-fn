package controller

import (
	"context"
	"fmt"
	"time"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
	"github.com/manmohanmirkar123/kube-fn/controller/internal/reconciler"
)

const revisionFinalizer = "fn.kube-fn.io/revision-finalizer"

// RevisionReconciler reconciles Revision CRs.
type RevisionReconciler struct {
	client.Client
	Scheme              *runtime.Scheme
	Recorder            record.EventRecorder
	KEDAHTTPAddonEnabled bool // true when keda-add-ons-http is installed in the cluster
}

// +kubebuilder:rbac:groups=fn.kube-fn.io,resources=revisions,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=fn.kube-fn.io,resources=revisions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=autoscaling,resources=horizontalpodautoscalers,verbs=get;list;watch;create;update;patch;delete

func (r *RevisionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logr.FromContextOrDiscard(ctx).WithValues("revision", req.Name, "namespace", req.Namespace)

	rev := &fnv1alpha1.Revision{}
	if err := r.Get(ctx, req.NamespacedName, rev); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	// Handle deletion
	if !rev.DeletionTimestamp.IsZero() {
		return r.handleRevisionDeletion(ctx, log, rev)
	}

	// Add finalizer
	if !controllerutil.ContainsFinalizer(rev, revisionFinalizer) {
		controllerutil.AddFinalizer(rev, revisionFinalizer)
		if err := r.Update(ctx, rev); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{Requeue: true}, nil
	}

	// Ensure Deployment
	depReconciler := reconciler.NewDeploymentReconciler(r.Client, r.Scheme)
	if err := depReconciler.EnsureDeployment(ctx, rev); err != nil {
		r.Recorder.Eventf(rev, corev1.EventTypeWarning, "DeploymentFailed",
			"Failed to reconcile Deployment: %v", err)
		return ctrl.Result{RequeueAfter: 15 * time.Second}, err
	}

	// Ensure Service
	svcReconciler := reconciler.NewServiceReconciler(r.Client, r.Scheme)
	if err := svcReconciler.EnsureService(ctx, rev); err != nil {
		log.Error(err, "reconciling service")
		return ctrl.Result{RequeueAfter: 15 * time.Second}, nil
	}

	// Ensure autoscaler — KEDA HTTP add-on when enabled, otherwise native HPA.
	hpaReconciler := reconciler.NewHPAReconciler(r.Client, r.Scheme)
	httpSOReconciler := reconciler.NewHTTPSOReconciler(r.Client, r.Scheme)
	useKEDA := r.KEDAHTTPAddonEnabled && rev.Spec.Config.Scaling.Provider != fnv1alpha1.AutoscalerHPA
	if useKEDA {
		if err := httpSOReconciler.EnsureHTTPScaledObject(ctx, rev); err != nil {
			log.Error(err, "reconciling HTTPScaledObject")
		}
		// Remove any stale HPA left from a previous provider setting.
		if err := hpaReconciler.DeleteHPA(ctx, rev); err != nil {
			log.Error(err, "removing stale HPA")
		}
	} else {
		if err := hpaReconciler.EnsureHPA(ctx, rev); err != nil {
			log.Error(err, "reconciling HPA")
		}
		// Remove any stale HTTPScaledObject left from a previous provider setting.
		if err := httpSOReconciler.DeleteHTTPScaledObject(ctx, rev); err != nil {
			log.Error(err, "removing stale HTTPScaledObject")
		}
	}

	// Sync status from Deployment
	if err := r.syncStatus(ctx, log, rev); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{RequeueAfter: 20 * time.Second}, nil
}

func (r *RevisionReconciler) handleRevisionDeletion(ctx context.Context, log logr.Logger, rev *fnv1alpha1.Revision) (ctrl.Result, error) {
	log.Info("deleting revision resources")

	// Scale down deployment before deletion to drain connections
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, dep); err == nil {
		zero := int32(0)
		dep.Spec.Replicas = &zero
		_ = r.Update(ctx, dep)
	}

	// Delete deployment and service (GC via owner refs, but belt-and-suspenders)
	depList := &appsv1.DeploymentList{}
	if err := r.List(ctx, depList, client.InNamespace(rev.Namespace),
		client.MatchingLabels{labelRevisionName: rev.Name}); err == nil {
		for i := range depList.Items {
			if err := r.Delete(ctx, &depList.Items[i]); client.IgnoreNotFound(err) != nil {
				log.Error(err, "deleting deployment")
			}
		}
	}

	controllerutil.RemoveFinalizer(rev, revisionFinalizer)
	return ctrl.Result{}, r.Update(ctx, rev)
}

func (r *RevisionReconciler) syncStatus(ctx context.Context, log logr.Logger, rev *fnv1alpha1.Revision) error {
	patch := client.MergeFrom(rev.DeepCopy())

	// Get Deployment status
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, dep); err != nil {
		if apierrors.IsNotFound(err) {
			rev.Status.Phase = fnv1alpha1.RevisionPhaseDeploying
		} else {
			return err
		}
	} else {
		rev.Status.ReadyReplicas = dep.Status.ReadyReplicas
		switch {
		case dep.Status.ReadyReplicas > 0:
			rev.Status.Phase = fnv1alpha1.RevisionPhaseActive
		case dep.Status.UnavailableReplicas > 0:
			rev.Status.Phase = fnv1alpha1.RevisionPhaseDeploying
		default:
			if rev.Spec.TrafficWeight == 0 {
				rev.Status.Phase = fnv1alpha1.RevisionPhaseInactive
			} else {
				rev.Status.Phase = fnv1alpha1.RevisionPhaseDeploying
			}
		}

		// Check for failed conditions
		for _, c := range dep.Status.Conditions {
			if c.Type == appsv1.DeploymentReplicaFailure && c.Status == corev1.ConditionTrue {
				rev.Status.Phase = fnv1alpha1.RevisionPhaseFailed
				setCondition(&rev.Status.Conditions, metav1.Condition{
					Type:    fnv1alpha1.RevisionReady,
					Status:  metav1.ConditionFalse,
					Reason:  "ReplicaFailure",
					Message: c.Message,
				})
			}
		}
	}

	readyStatus := metav1.ConditionFalse
	readyReason := "NotReady"
	if rev.Status.ReadyReplicas > 0 || (rev.Spec.Config.Scaling.MinReplicas == 0 && rev.Status.Phase == fnv1alpha1.RevisionPhaseInactive) {
		readyStatus = metav1.ConditionTrue
		readyReason = "Ready"
	}
	setCondition(&rev.Status.Conditions, metav1.Condition{
		Type:   fnv1alpha1.RevisionReady,
		Status: readyStatus,
		Reason: readyReason,
	})

	if rev.Status.CreatedAt == nil {
		now := metav1.Now()
		rev.Status.CreatedAt = &now
	}

	if err := r.Status().Patch(ctx, rev, patch); err != nil {
		return fmt.Errorf("patching revision status: %w", err)
	}
	return nil
}

// SetupWithManager registers the RevisionReconciler.
func (r *RevisionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&fnv1alpha1.Revision{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Complete(r)
}
