package status

import (
	"context"
	"testing"
	"time"

	op "github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type podsStub struct {
	pod  *core.Pod
	pods *core.PodList
}

func (p podsStub) Get(context.Context, string, string) (*core.Pod, error) { return p.pod, nil }
func (p podsStub) List(context.Context, string, string) (*core.PodList, error) {
	if p.pods == nil {
		return &core.PodList{}, nil
	}
	return p.pods, nil
}

type deploymentStub struct{ deployment *apps.Deployment }

func (d deploymentStub) Get(context.Context, string, string) (*apps.Deployment, error) {
	return d.deployment, nil
}

func testManager(t *testing.T, phase op.State) (*manager, *op.Application) {
	t.Helper()
	generation := int64(1)
	app := &op.Application{ObjectMeta: metav1.ObjectMeta{Name: "widget", Namespace: "test", Generation: 2}, Spec: op.ApplicationSpec{WidgetID: "widget", SourceCode: "code", RunID: "run-2", ReplicasCount: 1}, Status: op.ApplicationStatus{RunID: "run-1", Phase: phase, ObservedGeneration: &generation, InitializedAt: metav1.Now(), Error: op.ErrorState{Message: "old error"}}}
	scheme := runtime.NewScheme()
	_ = op.AddToScheme(scheme)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(app).WithObjects(app).Build()
	return NewManager(cli, nil, podsStub{}, nil, time.Second), app
}

func TestInitializeResetsErrorForNewGeneration(t *testing.T) {
	for _, phase := range []op.State{op.StateError, op.StateDeploymentReady, op.StateBuildStarted} {
		t.Run(string(phase), func(t *testing.T) {
			m, app := testManager(t, phase)
			if err := m.Initialize(context.Background(), app); err != nil {
				t.Fatal(err)
			}
			if app.Status.Phase != op.StateInitial || app.Status.RunID != "run-2" || app.Status.Error.Message != "" || *app.Status.ObservedGeneration != 2 {
				t.Fatalf("old status retained: %+v", app.Status)
			}
		})
	}
}

func TestBuildFailureAndTimeoutAreTerminal(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		m, app := testManager(t, op.StateBuildStarted)
		if err := m.Initialize(context.Background(), app); err != nil {
			t.Fatal(err)
		}
		m.podMgr = podsStub{pod: &core.Pod{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{op.RunLabel: "run-2"}}, Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ImagePullBackOff"}}}}}}}
		if timeout {
			app.Status.InitializedAt = metav1.NewTime(time.Now().Add(-16 * time.Minute))
		}
		result, err := m.CheckBuildReady(context.Background(), app)
		if err != nil {
			t.Fatal(err)
		}
		if result.Requeue || app.Status.Phase != op.StateError || app.Status.Error.Message == "" {
			t.Fatalf("failure not recorded: %+v", app.Status)
		}
	}
}

func TestDeploymentDoesNotReportOldAvailableReplicasReady(t *testing.T) {
	m, app := testManager(t, op.StateDeploymentStarted)
	if err := m.Initialize(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	dep := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Generation: 2}, Spec: apps.DeploymentSpec{Template: core.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{op.RunLabel: "run-1"}}}}, Status: apps.DeploymentStatus{AvailableReplicas: 1, UpdatedReplicas: 1, Replicas: 1, ObservedGeneration: 1}}
	m.deploymentMgr = deploymentStub{dep}
	dep.Status.Conditions = []apps.DeploymentCondition{{Type: apps.DeploymentProgressing, Status: core.ConditionFalse, Reason: "ProgressDeadlineExceeded"}}
	result, err := m.CheckDeployReady(context.Background(), app)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Requeue || app.Status.Phase == op.StateError {
		t.Fatal("old deployment incorrectly marked ready")
	}
	dep.Spec.Template.Labels[op.RunLabel] = "run-2"
	dep.Status.ObservedGeneration = 2
	dep.Status.Conditions = nil
	result, err = m.CheckDeployReady(context.Background(), app)
	if err != nil {
		t.Fatal(err)
	}
	if result.Requeue || app.Status.Phase != op.StateDeploymentReady {
		t.Fatal("current rollout did not become ready")
	}
}

func TestStaleReconcileCannotWriteNewRunStatus(t *testing.T) {
	m, app := testManager(t, op.StateDeploymentStarted)
	latest := app.DeepCopy()
	latest.Generation = 3
	latest.Spec.RunID = "run-3"
	if err := m.mgrClient.Update(context.Background(), latest); err != nil {
		t.Fatal(err)
	}
	if err := m.updateStatusFunc(context.Background(), app, func(app *op.Application) { app.Status.Phase = op.StateDeploymentReady }); err == nil {
		t.Fatal("stale status update allowed")
	}
	stored := &op.Application{}
	if err := m.mgrClient.Get(context.Background(), client.ObjectKeyFromObject(app), stored); err != nil {
		t.Fatal(err)
	}
	if stored.Status.Phase == op.StateDeploymentReady {
		t.Fatal("new run inherited old readiness")
	}
}
