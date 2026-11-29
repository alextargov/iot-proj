package controllers

import (
	"context"
	"testing"

	op "github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	controllerk8s "github.com/alextargov/iot-proj/components/controller/internal/k8s"
	"github.com/alextargov/iot-proj/components/controller/internal/k8s/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type statusStub struct{ initialized, operations int }

func (s *statusStub) Initialize(context.Context, *op.Application) error            { s.initialized++; return nil }
func (s *statusStub) ObtainCode(context.Context, *op.Application) error            { s.operations++; return nil }
func (s *statusStub) BuildImage(context.Context, *op.Application) error            { s.operations++; return nil }
func (s *statusStub) Deploy(context.Context, *op.Application) error                { s.operations++; return nil }
func (*statusStub) BuildError(context.Context, *op.Application) error              { return nil }
func (*statusStub) DeploymentError(context.Context, *op.Application, string) error { return nil }
func (s *statusStub) CheckBuildReady(context.Context, *op.Application) (*status.RequeueResult, error) {
	s.operations++
	return &status.RequeueResult{}, nil
}
func (s *statusStub) CheckDeployReady(context.Context, *op.Application) (*status.RequeueResult, error) {
	s.operations++
	return &status.RequeueResult{}, nil
}

func TestReconcileResetsEveryPhaseOnNewGeneration(t *testing.T) {
	for _, phase := range []op.State{op.StateDeploymentReady, op.StateError, op.StateBuildStarted} {
		t.Run(string(phase), func(t *testing.T) {
			observed := int64(1)
			app := &op.Application{ObjectMeta: metav1.ObjectMeta{Name: "widget", Namespace: "test", Generation: 2, Finalizers: []string{"application/delete-finalizer"}}, Spec: op.ApplicationSpec{RunID: "run-2"}, Status: op.ApplicationStatus{Phase: phase, ObservedGeneration: &observed, RunID: "run-1"}}
			scheme := runtime.NewScheme()
			_ = op.AddToScheme(scheme)
			cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()
			manager := &statusStub{}
			reconciler := NewApplicationReconciler(manager, controllerk8s.NewControllerClient(cli), nil, record.NewFakeRecorder(5))
			result, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "widget", Namespace: "test"}})
			if err != nil {
				t.Fatal(err)
			}
			if manager.initialized != 1 || manager.operations != 0 || result.RequeueAfter == 0 {
				t.Fatal("new spec did not reset old phase before executing")
			}
		})
	}
}
