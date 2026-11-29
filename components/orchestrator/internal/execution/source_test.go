package execution

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/k8s"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/stretchr/testify/require"
	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type storedSourceWidgets struct {
	widgetsStub
	code, workspace string
	timestamps      int
}

func (w *storedSourceWidgets) GetByID(ctx context.Context, id string) (*model.Widget, error) {
	widget, err := w.widgetsStub.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	widget.Code, widget.Workspace = w.code, w.workspace
	widget.Status, widget.Schedule = model.DeviceStatusInactive, nil
	return widget, nil
}

func (w *storedSourceWidgets) UpdateLastExecuted(context.Context, string) (time.Time, error) {
	w.timestamps++
	return time.Now(), nil
}

type storedSourceScheduler struct {
	schedulerStub
	reads int
	err   error
}

func (s *storedSourceScheduler) GetApplication(context.Context, string) (*k8s.Application, error) {
	s.reads++
	if s.err != nil {
		return nil, s.err
	}
	if s.app == nil {
		return nil, kubeerrors.NewNotFound(schema.GroupResource{Resource: "applications"}, testWidget)
	}
	copy := *s.app
	return &copy, nil
}

func newStoredSourceService() (*Service, *memoryRepo, *storedSourceWidgets, *storedSourceScheduler, context.Context) {
	repo := &memoryRepo{runs: map[string]*Run{}}
	w := &storedSourceWidgets{code: "console.log('seed starter');", workspace: "<xml><block type=\"text_print\"/></xml>"}
	scheduler := &storedSourceScheduler{}
	s := NewService(&memoryDB{repo: repo}, w, scheduler, nil)
	s.repo = repo
	return s, repo, w, scheduler, tenant.SaveToContext(context.Background(), testTenant)
}

func TestManualTriggerUsesSeedStyleStoredSourceWithoutExistingApplication(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(map[bool]string{false: "not-found", true: "stale-CR"}[stale], func(t *testing.T) {
			s, repo, w, scheduler, ctx := newStoredSourceService()
			if stale {
				scheduler.app = &k8s.Application{SourceCode: "stale", Workspace: "stale"}
			}
			scheduler.onSubmit = func() { require.Len(t, repo.runs, 1, "source must be durably queued before submission") }
			result, err := s.Trigger(ctx, testWidget, "MANUAL", nil)
			require.NoError(t, err)
			require.Equal(t, model.DeviceStatusInactive, result.Status)
			require.Equal(t, w.code, result.Code)
			require.Equal(t, w.workspace, result.Workspace)
			require.NotNil(t, result.LastExecutedAt)
			require.Equal(t, 1, w.timestamps)
			require.Equal(t, 1, scheduler.reads, "only submission recovery may read the CR, not source loading")
			require.Len(t, scheduler.submitted, 1)
			app := scheduler.submitted[0]
			require.Equal(t, w.code, app.SourceCode)
			require.Equal(t, w.workspace, app.Workspace)
			require.Equal(t, testTenant, app.TenantID)
			require.Equal(t, testWidget, app.WidgetID)
			run := repo.runs[app.RunID]
			require.Equal(t, "MANUAL", run.Trigger)
			require.Equal(t, w.code, run.SourceCode)
			require.Equal(t, w.workspace, run.Workspace)
			require.NotNil(t, run.SubmittedAt)
		})
	}
}

func TestStoredSourceUnavailableClusterKeepsRecoverableRun(t *testing.T) {
	s, repo, w, scheduler, ctx := newStoredSourceService()
	scheduler.err = errors.New("cluster unavailable")
	_, err := s.Trigger(ctx, testWidget, "MANUAL", nil)
	require.ErrorContains(t, err, "was queued")
	require.Len(t, repo.runs, 1)
	var queued *Run
	for _, run := range repo.runs {
		queued = run
	}
	require.Equal(t, w.code, queued.SourceCode)
	require.Equal(t, w.workspace, queued.Workspace)
	require.Nil(t, queued.SubmittedAt)
	require.Zero(t, w.timestamps)
	scheduler.err = nil
	require.NoError(t, s.Reconcile(ctx))
	require.Len(t, scheduler.submitted, 1)
	require.Equal(t, queued.ID, scheduler.submitted[0].RunID)
	require.NotNil(t, repo.runs[queued.ID].SubmittedAt)
}

func TestStoredSourceTriggerPreservesTenantScheduleAndEmptyCodeChecks(t *testing.T) {
	for _, scenario := range []string{"foreign", "inactive-schedule", "workspace-only"} {
		t.Run(scenario, func(t *testing.T) {
			s, repo, w, scheduler, ctx := newStoredSourceService()
			trigger := "MANUAL"
			switch scenario {
			case "foreign":
				ctx = tenant.SaveToContext(ctx, "foreign")
			case "inactive-schedule":
				trigger = "SCHEDULED"
			case "workspace-only":
				w.code = ""
				scheduler.app = &k8s.Application{SourceCode: "stale runnable code"}
			}
			_, err := s.Trigger(ctx, testWidget, trigger, nil)
			require.Error(t, err)
			require.Empty(t, repo.runs)
			require.Zero(t, scheduler.reads)
			require.Zero(t, w.timestamps)
		})
	}
}
