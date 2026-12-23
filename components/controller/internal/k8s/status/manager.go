package status

import (
	"context"
	"fmt"
	"github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"strconv"
	"time"

	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var log = ctrl.Log.WithName("manager")

// RequeueResult is returned when the reconciler should requeue after a delay
type RequeueResult struct {
	Requeue      bool
	RequeueAfter time.Duration
}

type statusUpdaterFunc func(application *v1alpha1.Application)

type Function interface {
	DeployCodeConfigmapWithOwner(ctx context.Context, application *v1alpha1.Application, contents string) error
	DeployImageBuilderWithOwner(ctx context.Context, application *v1alpha1.Application) error
	PushFunctionDeploymentWithOwner(ctx context.Context, application *v1alpha1.Application) error
	PushFunctionServiceWithOwner(ctx context.Context, application *v1alpha1.Application) error
	DeleteImageBuilder(ctx context.Context, name, namespace string) error
}

type PodManager interface {
	Get(ctx context.Context, name, namespace string) (*v1.Pod, error)
	List(ctx context.Context, namespace, selector string) (*v1.PodList, error)
}

type DeploymentManager interface {
	Get(ctx context.Context, name, namespace string) (*appsv1.Deployment, error)
}

// manager implements the StatusManager interface
type manager struct {
	mgrClient         client.Client
	function          Function
	podMgr            PodManager
	deploymentMgr     DeploymentManager
	reconnectInterval time.Duration
}

// NewManager constructs a manager instance
func NewManager(mgrClient client.Client, appCode Function, podMgr PodManager, deploymentMgr DeploymentManager, reconnectInterval time.Duration) *manager {
	return &manager{
		mgrClient:         mgrClient,
		function:          appCode,
		podMgr:            podMgr,
		deploymentMgr:     deploymentMgr,
		reconnectInterval: reconnectInterval,
	}
}

// Initialize sets the initial status of an Application CR.
// The method executes only if the generation of the Application CR mismatches the observed generation in the status,
// which allows the method to be used on the same resource over and over, for example when consecutive async requests
// are scheduled on the same Application CR and the old status should be wiped off.
func (m *manager) Initialize(ctx context.Context, application *v1alpha1.Application) error {
	if err := application.Validate(); err != nil {
		return err
	}

	status := &application.Status
	if status.ObservedGeneration != nil && application.ObjectMeta.Generation == *status.ObservedGeneration && status.RunID == application.Spec.RunID {
		return nil
	}

	logUpdateStatusWith(v1alpha1.StateInitial)
	return m.updateStatusFunc(ctx, application, func(application *v1alpha1.Application) {
		generation := application.Generation
		application.Status = v1alpha1.ApplicationStatus{ObservedGeneration: &generation, RunID: application.Spec.RunID, Phase: v1alpha1.StateInitial, InitializedAt: metav1.Now()}
	})
}

// BuildImage deploys the image builder and updates status to StateBuildStarted.
func (m *manager) BuildImage(ctx context.Context, application *v1alpha1.Application) error {
	if err := application.Validate(); err != nil {
		return err
	}

	// Code Obtained may have been persisted by a pre-upgrade controller with a
	// different source name. Ensure the generation-specific mount exists too.
	if err := m.function.DeployCodeConfigmapWithOwner(ctx, application, application.Spec.SourceCode); err != nil {
		return err
	}
	if err := m.function.DeployImageBuilderWithOwner(ctx, application); err != nil {
		log.Error(err, "while deploying image builder")
		return err
	}

	logUpdateStatusWith(v1alpha1.StateBuildStarted)
	return m.updateStatusFunc(ctx, application, func(application *v1alpha1.Application) {
		status := &application.Status
		status.Phase = v1alpha1.StateBuildStarted
	})
}

// BuildError sets the error status for a build failure and transitions the
// Application to the terminal StateError phase so the reconciler stops
// requeuing it.
func (m *manager) BuildError(ctx context.Context, application *v1alpha1.Application) error {
	if err := application.Validate(); err != nil {
		return err
	}

	logUpdateStatusWith(v1alpha1.StateError)
	return m.updateStatusFunc(ctx, application, func(application *v1alpha1.Application) {
		status := &application.Status
		status.Phase = v1alpha1.StateError
		status.Error = v1alpha1.ErrorState{
			Type:    v1alpha1.BuildErrorType,
			Message: "build error",
		}
	})
}

// ObtainCode creates the code configmap and updates status to StateCodeObtained.
func (m *manager) ObtainCode(ctx context.Context, application *v1alpha1.Application) error {
	if err := application.Validate(); err != nil {
		return err
	}

	code := application.Spec.SourceCode

	if err := m.function.DeployCodeConfigmapWithOwner(ctx, application, code); err != nil {
		return err
	}

	logUpdateStatusWith(v1alpha1.StateCodeObtained)
	return m.updateStatusFunc(ctx, application, func(application *v1alpha1.Application) {
		status := &application.Status
		status.Phase = v1alpha1.StateCodeObtained
	})
}

// CheckBuildReady checks if the builder pod has completed. Returns a RequeueResult indicating
// whether the reconciler should requeue (build still in progress) or proceed (build complete).
// This replaces the blocking WatchBuildReady method with a non-blocking check pattern.
func (m *manager) CheckBuildReady(ctx context.Context, application *v1alpha1.Application) (*RequeueResult, error) {
	builderName := v1alpha1.BuilderName(application)
	if timedOut(application) {
		return &RequeueResult{}, m.fail(ctx, application, v1alpha1.BuildErrorType, "Build timed out after 15 minutes")
	}

	pod, err := m.podMgr.Get(ctx, builderName, application.Namespace)
	if err != nil {
		log.Error(err, fmt.Sprintf("Could not get builder pod %s", builderName))
		if !kubeerrors.IsNotFound(err) {
			return nil, err
		}
		// Recover an evicted builder or an in-progress run created by an older
		// controller whose artifacts did not include the spec generation.
		if err := m.ObtainCode(ctx, application); err != nil {
			return nil, err
		}
		return &RequeueResult{Requeue: true, RequeueAfter: m.reconnectInterval}, nil
	}

	log.Info(fmt.Sprintf("Builder pod %s phase: %s", builderName, pod.Status.Phase))
	if pod.Labels[v1alpha1.RunLabel] != v1alpha1.ExecutionKey(application) {
		return nil, fmt.Errorf("builder run mismatch")
	}
	if reason := podFailure(pod); reason != "" {
		return &RequeueResult{}, m.fail(ctx, application, v1alpha1.BuildErrorType, "Build failed: "+reason)
	}

	switch pod.Status.Phase {
	case v1.PodSucceeded:
		// Build completed successfully, update status
		logUpdateStatusWith(v1alpha1.StateBuildReady)
		if err := m.updateStatusFunc(ctx, application, func(application *v1alpha1.Application) {
			status := &application.Status
			status.Phase = v1alpha1.StateBuildReady
		}); err != nil {
			return nil, err
		}
		// No requeue needed, status change will trigger next reconcile
		return &RequeueResult{Requeue: false}, nil

	case v1.PodFailed:
		// Build failed
		log.Info(fmt.Sprintf("Builder pod %s failed", builderName))
		if err := m.BuildError(ctx, application); err != nil {
			return nil, err
		}
		return &RequeueResult{Requeue: false}, nil

	default:
		// Build still in progress (Pending, Running, Unknown)
		log.Info(fmt.Sprintf("Builder pod %s still running, will requeue", builderName))
		return &RequeueResult{Requeue: true, RequeueAfter: m.reconnectInterval}, nil
	}
}

// Deploy creates the deployment and service, then updates status to StateDeploymentStarted.
func (m *manager) Deploy(ctx context.Context, application *v1alpha1.Application) error {
	if err := application.Validate(); err != nil {
		return err
	}

	// Build Ready can survive a controller upgrade. A completed builder for the
	// old naming scheme does not imply that this generation's image was pushed.
	builder, err := m.podMgr.Get(ctx, v1alpha1.BuilderName(application), application.Namespace)
	if kubeerrors.IsNotFound(err) {
		return m.ObtainCode(ctx, application)
	}
	if err != nil {
		return err
	}
	if builder.Status.Phase != v1.PodSucceeded {
		return m.BuildImage(ctx, application)
	}

	// Keep the builder pod for bounded log retrieval; the builder prunes old runs.

	log.Info("Creating Function Deployment")
	if err := m.function.PushFunctionDeploymentWithOwner(ctx, application); err != nil {
		log.Error(err, fmt.Sprintf("while pushing deployment to cluster with name \"%s\"", application.Name))
		return err
	}

	log.Info("Creating Function Service")
	if err := m.function.PushFunctionServiceWithOwner(ctx, application); err != nil {
		log.Error(err, fmt.Sprintf("while pushing service to cluster with name \"%s\"", application.Name))
		return err
	}

	logUpdateStatusWith(v1alpha1.StateDeploymentStarted)
	return m.updateStatusFunc(ctx, application, func(application *v1alpha1.Application) {
		status := &application.Status
		status.Phase = v1alpha1.StateDeploymentStarted
	})
}

// DeploymentError sets the error status for a deployment failure and
// transitions the Application to the terminal StateError phase so the
// reconciler stops requeuing it.
func (m *manager) DeploymentError(ctx context.Context, application *v1alpha1.Application, errMsg string) error {
	if err := application.Validate(); err != nil {
		return err
	}

	logUpdateStatusWith(v1alpha1.StateError)
	return m.updateStatusFunc(ctx, application, func(application *v1alpha1.Application) {
		status := &application.Status
		status.Phase = v1alpha1.StateError
		status.Error = v1alpha1.ErrorState{
			Type:    v1alpha1.DeploymentErrorType,
			Message: errMsg,
		}
	})
}

// CheckDeployReady checks if the deployment is ready. Returns a RequeueResult indicating
// whether the reconciler should requeue (deployment not ready) or proceed (deployment ready).
// This replaces the blocking WatchDeployReady method with a non-blocking check pattern.
func (m *manager) CheckDeployReady(ctx context.Context, application *v1alpha1.Application) (*RequeueResult, error) {
	if timedOut(application) {
		return &RequeueResult{}, m.DeploymentError(ctx, application, "Deployment timed out after 15 minutes")
	}
	deployment, err := m.deploymentMgr.Get(ctx, application.Name, application.Namespace)
	if err != nil {
		log.Error(err, fmt.Sprintf("Could not get deployment %s", application.Name))
		if !kubeerrors.IsNotFound(err) {
			return nil, err
		}
		return &RequeueResult{Requeue: true, RequeueAfter: m.reconnectInterval}, nil
	}

	log.Info(fmt.Sprintf("Deployment %s: available replicas %d", application.Name, deployment.Status.AvailableReplicas))
	// Old availability AND old failure conditions belong to the previous
	// rollout. Do not fail a retry before the Deployment controller observes it.
	if deployment.Spec.Template.Labels[v1alpha1.RunLabel] != v1alpha1.ExecutionKey(application) || deployment.Status.ObservedGeneration < deployment.Generation {
		return &RequeueResult{Requeue: true, RequeueAfter: m.reconnectInterval}, nil
	}
	generation := deployment.Spec.Template.Labels[v1alpha1.GenerationLabel]
	// Missing generation labels belong to pre-upgrade workloads. They remain
	// monitorable until a spec update rolls them onto generation-specific images.
	if generation != "" && generation != strconv.FormatInt(application.Generation, 10) {
		return &RequeueResult{Requeue: true, RequeueAfter: m.reconnectInterval}, nil
	}

	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentProgressing && condition.Status == v1.ConditionFalse && condition.Reason == "ProgressDeadlineExceeded" {
			return &RequeueResult{}, m.DeploymentError(ctx, application, "Deployment progress deadline exceeded")
		}
	}
	selector := v1alpha1.RunLabel + "=" + v1alpha1.ExecutionKey(application) + "," + v1alpha1.WidgetLabel + "=" + application.Spec.WidgetID + "," + v1alpha1.ComponentLabel + "=workload"
	if generation != "" {
		selector += "," + v1alpha1.GenerationLabel + "=" + generation
	}
	pods, err := m.podMgr.List(ctx, application.Namespace, selector)
	if err != nil {
		return nil, err
	}
	for i := range pods.Items {
		if reason := podFailure(&pods.Items[i]); reason != "" {
			return &RequeueResult{}, m.DeploymentError(ctx, application, "Workload failed: "+reason)
		}
	}
	desired := int32(application.Spec.ReplicasCount)
	if deployment.Status.UpdatedReplicas >= desired && deployment.Status.AvailableReplicas >= desired && deployment.Status.Replicas == desired {
		if application.Status.Phase == v1alpha1.StateDeploymentReady {
			return &RequeueResult{}, nil
		}
		// Deployment is ready
		logUpdateStatusWith(v1alpha1.StateDeploymentReady)
		if err := m.updateStatusFunc(ctx, application, func(application *v1alpha1.Application) {
			status := &application.Status
			status.Phase = v1alpha1.StateDeploymentReady
		}); err != nil {
			return nil, err
		}
		// No requeue needed, we're done
		return &RequeueResult{Requeue: false}, nil
	}

	// Deployment not ready yet
	log.Info(fmt.Sprintf("Deployment %s not ready yet, will requeue", application.Name))
	return &RequeueResult{Requeue: true, RequeueAfter: m.reconnectInterval}, nil
}

func (m *manager) updateStatusFunc(ctx context.Context, application *v1alpha1.Application, statusUpdaterFunc statusUpdaterFunc) error {
	generation, runID := application.Generation, application.Spec.RunID
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &v1alpha1.Application{}
		if err := m.mgrClient.Get(ctx, client.ObjectKeyFromObject(application), latest); err != nil {
			return err
		}
		if latest.Generation != generation || latest.Spec.RunID != runID {
			return fmt.Errorf("application was superseded during reconciliation")
		}
		statusUpdaterFunc(latest)
		if err := m.mgrClient.Status().Update(ctx, latest); err != nil {
			return err
		}
		application.Status = latest.Status
		application.ResourceVersion = latest.ResourceVersion
		return nil
	})
}

func timedOut(application *v1alpha1.Application) bool {
	return application.Status.Phase != v1alpha1.StateDeploymentReady && !application.Status.InitializedAt.IsZero() && time.Since(application.Status.InitializedAt.Time) > 15*time.Minute
}

// Reasons only: termination messages may contain source code or credentials.
func podFailure(pod *v1.Pod) string {
	for _, container := range append(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses...) {
		if state := container.State.Terminated; state != nil && state.ExitCode != 0 {
			return fmt.Sprintf("container terminated (%s, exit %d)", state.Reason, state.ExitCode)
		}
		if state := container.State.Waiting; state != nil {
			switch state.Reason {
			case "CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull", "CreateContainerConfigError", "InvalidImageName":
				return state.Reason
			}
		}
	}
	if pod.Status.Phase == v1.PodFailed {
		return "pod failed"
	}
	return ""
}

func (m *manager) fail(ctx context.Context, application *v1alpha1.Application, kind v1alpha1.ErrorType, message string) error {
	return m.updateStatusFunc(ctx, application, func(app *v1alpha1.Application) {
		app.Status.Phase = v1alpha1.StateError
		app.Status.Error = v1alpha1.ErrorState{Type: kind, Message: message}
	})
}

func logUpdateStatusWith(state v1alpha1.State) {
	log.Info(fmt.Sprintf("Updating status phase to \"%s\"", state))
}
