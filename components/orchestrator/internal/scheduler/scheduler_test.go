package scheduler

import (
	"context"
	"os"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/k8s"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
)

type executionStub struct {
	t     *testing.T
	calls int
}

func (e *executionStub) Trigger(ctx context.Context, id, trigger string, app *k8s.Application) (*model.Widget, error) {
	e.calls++
	scope, err := tenant.LoadFromContext(ctx)
	if err != nil || scope != "tenant" || trigger != "SCHEDULED" {
		e.t.Fatal("cron tenant/trigger lost")
	}
	if ctx.Err() != nil {
		e.t.Fatal("cron reused canceled request context")
	}
	if _, err := persistence.FromCtx(ctx); err == nil {
		e.t.Fatal("cron reused request transaction")
	}
	return nil, nil
}

func TestCronRestoresTenantWithoutCapturingRequestContext(t *testing.T) {
	logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stdout.Name()})
	scheduler := New(nil, nil)
	exec := &executionStub{t: t}
	scheduler.SetExecutionService(exec)
	request, cancel := context.WithCancel(context.Background())
	schedule := "* * * * *"
	if err := scheduler.AddJob(request, &model.Widget{ID: "widget", TenantID: "tenant", Schedule: &schedule}); err != nil {
		t.Fatal(err)
	}
	cancel()
	scheduler.cron.Entry(scheduler.jobs["widget"]).Job.Run()
	if exec.calls != 1 {
		t.Fatal("cron did not trigger durable service")
	}
}
