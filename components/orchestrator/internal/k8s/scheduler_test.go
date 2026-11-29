package k8s

import (
	"context"
	"testing"

	op "github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

type applicationClientStub struct {
	app     *op.Application
	deletes int
}

func (c *applicationClientStub) Get(context.Context, string, metav1.GetOptions) (*op.Application, error) {
	if c.app == nil {
		return nil, kubeerrors.NewNotFound(schema.GroupResource{Resource: "applications"}, "widget")
	}
	return c.app.DeepCopy(), nil
}
func (c *applicationClientStub) Create(_ context.Context, app *op.Application) (*op.Application, error) {
	c.app = app.DeepCopy()
	c.app.UID = types.UID("uid")
	return c.app, nil
}
func (c *applicationClientStub) Update(_ context.Context, app *op.Application) (*op.Application, error) {
	c.app = app.DeepCopy()
	return c.app, nil
}
func (c *applicationClientStub) Delete(context.Context, string, metav1.DeleteOptions) error {
	c.deletes++
	c.app = nil
	return nil
}

func TestScheduleChangesRunAndPreservesWorkspaceDefaults(t *testing.T) {
	client := &applicationClientStub{}
	scheduler := NewScheduler(client)
	ctx := tenant.SaveToContext(context.Background(), "tenant")
	if _, err := scheduler.Schedule(ctx, &Application{WidgetID: "widget", SourceCode: "same", Workspace: "xml"}); err != nil {
		t.Fatal(err)
	}
	first := client.app.Spec.RunID
	if _, err := scheduler.Schedule(ctx, &Application{WidgetID: "widget", SourceCode: "same", Workspace: "xml"}); err != nil {
		t.Fatal(err)
	}
	if first == "" || first == client.app.Spec.RunID {
		t.Fatal("identical trigger did not change run ID")
	}
	if client.app.Spec.Workspace != "xml" || client.app.Spec.NodeVersion == "" || client.app.Spec.ReplicasCount != 1 {
		t.Fatal("workspace/defaults lost")
	}
	app, err := scheduler.GetApplication(ctx, "widget")
	if err != nil || app.RunID != client.app.Spec.RunID || app.Workspace != "xml" {
		t.Fatal("run/source readback failed")
	}
}

func TestSchedulerAndDeletionRejectOtherTenant(t *testing.T) {
	client := &applicationClientStub{app: &op.Application{Spec: op.ApplicationSpec{TenantID: "owner"}}}
	scheduler := NewScheduler(client)
	ctx := tenant.SaveToContext(context.Background(), "other")
	if _, err := scheduler.GetApplication(ctx, "widget"); err == nil {
		t.Fatal("other tenant read Application")
	}
	if _, err := scheduler.Schedule(ctx, &Application{WidgetID: "widget"}); err == nil {
		t.Fatal("other tenant replaced Application")
	}
	if err := scheduler.DeleteApplication(ctx, "widget"); err == nil || client.deletes != 0 {
		t.Fatal("other tenant deleted Application")
	}
	if err := scheduler.DeleteApplication(tenant.SaveToContext(ctx, "owner"), "widget"); err != nil || client.deletes != 1 {
		t.Fatal("owner could not clean up workload")
	}
}
