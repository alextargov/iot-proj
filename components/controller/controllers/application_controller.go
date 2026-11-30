package controllers

import (
	"context"
	"fmt"
	opv1alpha1 "github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	logger "github.com/alextargov/iot-proj/components/controller/internal/log"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"time"
)

// ApplicationReconciler reconciles a Application object
type ApplicationReconciler struct {
	statusManager StatusManager
	k8sClient     KubernetesClient
	Scheme        *runtime.Scheme
	function      Function
	Recorder      record.EventRecorder
}

type Function interface {
	DeleteFunctionResources(ctx context.Context, name, namespace string) error
}

func NewApplicationReconciler(statusManager StatusManager, k8sClient KubernetesClient, function Function, recorder record.EventRecorder) *ApplicationReconciler {
	return &ApplicationReconciler{
		statusManager: statusManager,
		k8sClient:     k8sClient,
		function:      function,
		Recorder:      recorder,
	}
}

//+kubebuilder:rbac:groups=func.controller,resources=applications,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=func.controller,resources=applications/status,verbs=get;update;patch
//+kubebuilder:rbac:groups=func.controller,resources=applications/finalizers,verbs=update
//+kubebuilder:rbac:groups="",resources=pods;services;configmaps,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups="",resources=events,verbs=create;patch

func (r *ApplicationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	log := ctrl.Log.WithValues("application", req.NamespacedName)
	ctx = logger.ContextWithLogger(ctx, log)

	application, err := r.k8sClient.Get(ctx, req.NamespacedName)
	if err != nil {
		return r.handleGetError(ctx, req.NamespacedName, err)
	}

	data := "Reconciles " + string(application.Status.Phase)
	logger.C(ctx).Info(data)

	finalizer := "application/delete-finalizer"

	if application.ObjectMeta.DeletionTimestamp == nil || application.ObjectMeta.DeletionTimestamp.IsZero() {
		if !controllerutil.ContainsFinalizer(application, finalizer) {
			logger.C(ctx).Info("Finalizer does not exists. Will try to add it.")
			controllerutil.AddFinalizer(application, finalizer)
			if err := r.k8sClient.Update(ctx, application); err != nil {
				return ctrl.Result{}, err
			}
		}

	} else {
		if controllerutil.ContainsFinalizer(application, finalizer) {
			logger.C(ctx).Info(fmt.Sprintf("Application \"%s\" is being deleted. Will remove finalizer and delete related resources.", application.Name))

			if err := r.function.DeleteFunctionResources(ctx, application.Name, application.Namespace); err != nil {
				return ctrl.Result{}, err
			}

			controllerutil.RemoveFinalizer(application, finalizer)
			if err := r.k8sClient.Update(ctx, application); err != nil {
				return ctrl.Result{}, err
			}
		}

		return ctrl.Result{}, nil
	}

	// Reset terminal and in-progress states whenever a new spec is submitted.
	// Initialize also clears the old error and binds status to this run.
	if application.Status.ObservedGeneration == nil || *application.Status.ObservedGeneration != application.Generation || application.Status.RunID != application.Spec.RunID {
		if err := r.statusManager.Initialize(ctx, application); err != nil {
			return r.handleInitializationError(ctx, application, err)
		}
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}
	if application.Status.Phase != opv1alpha1.StateDeploymentReady && application.Status.Phase != opv1alpha1.StateError && !application.Status.InitializedAt.IsZero() && time.Since(application.Status.InitializedAt.Time) > 15*time.Minute {
		if err := r.statusManager.DeploymentError(ctx, application, "Deployment pipeline timed out after 15 minutes"); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	switch application.Status.Phase {
	case "":
		if err := r.statusManager.Initialize(ctx, application); err != nil {
			return r.handleInitializationError(ctx, application, err)
		}
		r.Recorder.Event(application, corev1.EventTypeNormal, "Initialized", "Application initialized successfully")
	case opv1alpha1.StateInitial:
		if err := r.statusManager.ObtainCode(ctx, application); err != nil {
			return r.handleError(ctx, application, err, opv1alpha1.StateInitial, application.Name)
		}
		r.Recorder.Event(application, corev1.EventTypeNormal, "CodeObtained", "Source code obtained successfully")
	case opv1alpha1.StateCodeObtained:
		if err := r.statusManager.BuildImage(ctx, application); err != nil {
			return r.handleError(ctx, application, err, opv1alpha1.StateCodeObtained, application.Name)
		}
		r.Recorder.Event(application, corev1.EventTypeNormal, "BuildStarted", "Image build started")
	case opv1alpha1.StateBuildStarted:
		// Non-blocking check - requeue if build not ready yet
		result, err := r.statusManager.CheckBuildReady(ctx, application)
		if err != nil {
			return r.handleError(ctx, application, err, opv1alpha1.StateBuildStarted, application.Name)
		}
		if result != nil && result.Requeue {
			return ctrl.Result{RequeueAfter: result.RequeueAfter}, nil
		}
		if application.Status.Phase == opv1alpha1.StateBuildReady {
			r.Recorder.Event(application, corev1.EventTypeNormal, "BuildReady", "Image build completed successfully")
		}
	case opv1alpha1.StateBuildReady:
		if err := r.statusManager.Deploy(ctx, application); err != nil {
			return r.handleError(ctx, application, err, opv1alpha1.StateBuildReady, application.Name)
		}
		if application.Status.Phase == opv1alpha1.StateDeploymentStarted {
			r.Recorder.Event(application, corev1.EventTypeNormal, "DeploymentStarted", "Deployment started")
		}
	case opv1alpha1.StateDeploymentStarted:
		// Non-blocking check - requeue if deployment not ready yet
		result, err := r.statusManager.CheckDeployReady(ctx, application)
		if err != nil {
			return r.handleError(ctx, application, err, opv1alpha1.StateDeploymentStarted, application.Name)
		}
		if result != nil && result.Requeue {
			return ctrl.Result{RequeueAfter: result.RequeueAfter}, nil
		}
		if application.Status.Phase == opv1alpha1.StateDeploymentReady {
			r.Recorder.Event(application, corev1.EventTypeNormal, "DeploymentReady", "Application deployed and ready (JavaScript completion is not tracked)")
		}
	case opv1alpha1.StateDeploymentReady:
		// This is a long-running workload, not a completed JS job. Continue
		// detecting crash/image-pull failures until a newer run replaces it.
		if _, err := r.statusManager.CheckDeployReady(ctx, application); err != nil {
			return ctrl.Result{}, err
		}
		if application.Status.Phase == opv1alpha1.StateDeploymentReady {
			return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
		}
	case opv1alpha1.StateError:
		// Terminal failure state: the error detail lives in Status.Error. Do not
		// requeue — the Application must be updated (new generation) to retry.
		logger.C(ctx).Info(fmt.Sprintf("Application is in error state: %s - %s", application.Status.Error.Type, application.Status.Error.Message))
	}

	// Explicit requeue also covers lost/delayed child and status watch events.
	if application.Status.Phase != opv1alpha1.StateDeploymentReady && application.Status.Phase != opv1alpha1.StateError {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

func (r ApplicationReconciler) handleGetError(ctx context.Context, namespacedName types.NamespacedName, err error) (ctrl.Result, error) {
	logger.C(ctx).Error(err, fmt.Sprintf("Unable to retrieve %s resource from API server", namespacedName))
	if kubeerrors.IsNotFound(err) {
		logger.C(ctx).Error(err, fmt.Sprintf("%s resource was not found in API server", namespacedName))
		return ctrl.Result{}, nil
	}

	return ctrl.Result{}, err
}

func (r ApplicationReconciler) handleInitializationError(ctx context.Context, app *opv1alpha1.Application, err error) (ctrl.Result, error) {
	logger.C(ctx).Error(err, "Failed to initialize operation status")
	r.Recorder.Event(app, corev1.EventTypeWarning, "InitializationFailed", fmt.Sprintf("Failed to initialize: %v", err))
	return ctrl.Result{}, err
}

func (r ApplicationReconciler) handleError(ctx context.Context, app *opv1alpha1.Application, err error, op opv1alpha1.State, appName string) (ctrl.Result, error) {
	msg := fmt.Sprintf("Failed to do operation %s for application %s", op, appName)
	logger.C(ctx).Error(err, msg)

	// Record appropriate warning event based on the operation phase
	var reason, message string
	switch op {
	case opv1alpha1.StateInitial:
		reason = "CodeObtainFailed"
		message = fmt.Sprintf("Failed to obtain source code: %v", err)
	case opv1alpha1.StateCodeObtained:
		reason = "BuildFailed"
		message = fmt.Sprintf("Failed to start image build: %v", err)
	case opv1alpha1.StateBuildStarted:
		reason = "BuildError"
		message = fmt.Sprintf("Image build failed: %v", err)
	case opv1alpha1.StateBuildReady:
		reason = "DeploymentFailed"
		message = fmt.Sprintf("Failed to start deployment: %v", err)
	case opv1alpha1.StateDeploymentStarted:
		reason = "DeploymentError"
		message = fmt.Sprintf("Deployment failed: %v", err)
	default:
		reason = "ReconcileError"
		message = fmt.Sprintf("Reconciliation failed at phase %s: %v", op, err)
	}
	r.Recorder.Event(app, corev1.EventTypeWarning, reason, message)

	return ctrl.Result{}, err
}

// SetupWithManager sets up the controller with the Manager.
func (r *ApplicationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&opv1alpha1.Application{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&corev1.Pod{}).
		Complete(r)
}
