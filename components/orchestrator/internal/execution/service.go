package execution

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/k8s"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/pagination"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
)

const MaxLogBytes = 64 * 1024
const MaxTailLines = 1000
const MaxPageSize = 100

type WidgetService interface {
	GetByID(context.Context, string) (*model.Widget, error)
	UpdateLastExecuted(context.Context, string) (time.Time, error)
}
type LogReader interface {
	ReadLogs(context.Context, string, string, string, int) (string, error)
}

type Service struct {
	transact    persistence.Transactioner
	widgets     WidgetService
	scheduler   k8s.Scheduler
	logs        LogReader
	repo        Repository
	triggerGate chan struct{}
}

func NewService(tx persistence.Transactioner, widgets WidgetService, scheduler k8s.Scheduler, logs LogReader) *Service {
	return &Service{transact: tx, widgets: widgets, scheduler: scheduler, logs: logs, repo: NewRepository(), triggerGate: make(chan struct{}, 1)}
}

func (s *Service) transaction(ctx context.Context, fn func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var tx persistence.PersistenceTx
	var err error
	if contextual, ok := s.transact.(interface {
		BeginContext(context.Context) (persistence.PersistenceTx, error)
	}); ok {
		tx, err = contextual.BeginContext(ctx)
	} else {
		tx, err = s.transact.Begin()
	}
	if err != nil {
		return err
	}
	defer s.transact.RollbackUnlessCommitted(ctx, tx)
	// Bound lock waits and statements even though the shared transaction API
	// does not yet offer BeginTx(ctx).
	if _, err := tx.ExecContext(ctx, `SET LOCAL statement_timeout = '10s'`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '2s'`); err != nil {
		return err
	}
	if err := fn(persistence.SaveToContext(ctx, tx)); err != nil {
		return err
	}
	return tx.Commit()
}

// Trigger commits the run before contacting Kubernetes. Submission errors are
// ambiguous: Start recovers the queued run with the same ID, even if Kubernetes
// accepted the write before the request or database transaction failed.
// app is supplied on source updates; nil prefers database source and uses the
// Application only for legacy widgets with both stored source fields empty.
func (s *Service) Trigger(ctx context.Context, widgetID, trigger string, app *k8s.Application) (*model.Widget, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if uuid.Validate(widgetID) != nil {
		return nil, fmt.Errorf("invalid widget ID")
	}
	if trigger != "MANUAL" && trigger != "SCHEDULED" && trigger != "UPDATE" {
		return nil, fmt.Errorf("invalid execution trigger")
	}
	select {
	case s.triggerGate <- struct{}{}:
		defer func() { <-s.triggerGate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var widget *model.Widget
	if err := s.transaction(ctx, func(ctx context.Context) error {
		var err error
		widget, err = s.widgets.GetByID(ctx, widgetID)
		return err
	}); err != nil {
		return nil, err
	}
	if trigger == "SCHEDULED" && (widget.Status != model.DeviceStatusActive || widget.Schedule == nil) {
		return nil, fmt.Errorf("widget schedule is inactive")
	}
	if app == nil {
		if widget.Code != "" || widget.Workspace != "" {
			app = &k8s.Application{SourceCode: widget.Code, Workspace: widget.Workspace}
		} else {
			app, err = s.scheduler.GetApplication(ctx, widgetID)
			if err != nil {
				return nil, fmt.Errorf("cannot load widget source: %w", err)
			}
			if app == nil {
				return nil, fmt.Errorf("widget has no Application source")
			}
		}
	}
	if strings.TrimSpace(app.SourceCode) == "" {
		return nil, fmt.Errorf("widget source is empty")
	}
	if len(app.SourceCode) > 1048576 || len(app.Workspace) > 1048576 {
		return nil, fmt.Errorf("widget source/workspace exceeds 1 MiB limit")
	}
	appCopy := *app
	app = &appCopy
	app.WidgetID, app.TenantID, app.RunID = widgetID, tnt, uuid.NewString()
	now := time.Now().UTC()
	run := &Run{ID: app.RunID, WidgetID: widgetID, TenantID: tnt, Status: "QUEUED", Trigger: trigger, CreatedAt: now, UpdatedAt: now, SourceCode: app.SourceCode, Workspace: app.Workspace}
	if err := s.transaction(ctx, func(ctx context.Context) error { return s.repo.Insert(ctx, run) }); err != nil {
		return nil, err
	}
	if err := s.submit(ctx, run); err != nil {
		// Do not save this observer's copy: a worker may have submitted or advanced
		// the same row while this request waited for the widget lock. A commit or
		// transport failure also cannot prove that the Kubernetes write failed.
		return nil, fmt.Errorf("execution %s was queued, but submission could not be confirmed: %w", run.ID, err)
	}
	if run.Status == "SUPERSEDED" || run.Status == "FAILED" {
		return nil, fmt.Errorf("execution was not submitted because it is %s", run.Status)
	}
	widget.LastExecutedAt = run.SubmittedAt
	widget.Code, widget.Workspace = app.SourceCode, app.Workspace
	return widget, nil
}

// A row lock serializes submissions across orchestrator replicas. Recheck the
// latest durable run while holding it so delayed queued work cannot overwrite
// a newer manual/cron trigger. A crash after the CR write retries the SAME ID.
func (s *Service) submit(ctx context.Context, run *Run) error {
	return s.transaction(ctx, func(ctx context.Context) error {
		db, err := persistence.FromCtx(ctx)
		if err != nil {
			return err
		}
		var id string
		if err := db.GetContext(ctx, &id, `SELECT id FROM widgets WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, run.WidgetID, run.TenantID); err != nil {
			return err
		}
		stored, err := s.repo.Get(ctx, run.TenantID, run.WidgetID, run.ID)
		if err != nil {
			return err
		}
		*run = *stored
		if run.Status != "QUEUED" {
			return nil
		}
		var newer bool
		// Exclude self explicitly: PostgreSQL rounds timestamps to microseconds,
		// while freshly enqueued Go timestamps may still have nanoseconds.
		if err := db.GetContext(ctx, &newer, `SELECT EXISTS(SELECT 1 FROM widget_executions WHERE widget_id=$1 AND tenant_id=$2 AND id<>$4 AND (created_at,id)>($3,$4))`, run.WidgetID, run.TenantID, run.CreatedAt, run.ID); err != nil {
			return err
		}
		if newer {
			run.Status, run.Message = "SUPERSEDED", "Replaced before submission by a newer execution"
			now := time.Now().UTC()
			run.UpdatedAt = now
			run.FinishedAt = &now
			return s.repo.Save(ctx, run)
		}
		app, err := s.scheduler.GetApplication(ctx, run.WidgetID)
		if err != nil && !kubeerrors.IsNotFound(err) {
			return err // An unavailable API is not evidence that the run is absent.
		}
		if app == nil || app.RunID != run.ID {
			if run.SubmittedAt != nil {
				return nil // A confirmed submission must not overwrite a replacement.
			}
			// Check the actual CR before expiring queued work: an older ambiguous
			// write may already be running and must be recovered, not failed.
			if time.Since(run.CreatedAt) > 20*time.Minute {
				now := time.Now().UTC()
				run.Status, run.Message = "FAILED", "Execution submission timed out after 20 minutes"
				run.UpdatedAt, run.FinishedAt = now, &now
				return s.repo.Save(ctx, run)
			}
			if _, err := s.scheduler.Schedule(ctx, &k8s.Application{WidgetID: run.WidgetID, TenantID: run.TenantID, RunID: run.ID, SourceCode: run.SourceCode, Workspace: run.Workspace}); err != nil {
				return err
			}
		}
		if run.SubmittedAt == nil {
			at, err := s.widgets.UpdateLastExecuted(ctx, run.WidgetID)
			if err != nil {
				return err
			}
			run.SubmittedAt = &at
			run.UpdatedAt = at
			return s.repo.Save(ctx, run)
		}
		return nil
	})
}

func (s *Service) List(ctx context.Context, widgetID string, first int, after string) ([]*Run, *pagination.Page, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	if first < 1 || first > MaxPageSize {
		return nil, nil, 0, fmt.Errorf("first must be between 1 and %d", MaxPageSize)
	}
	if uuid.Validate(widgetID) != nil {
		return nil, nil, 0, fmt.Errorf("invalid widget ID")
	}
	var runs []*Run
	var page *pagination.Page
	var count int
	err = s.transaction(ctx, func(ctx context.Context) error {
		if _, err := s.widgets.GetByID(ctx, widgetID); err != nil {
			return err
		}
		var err error
		runs, page, count, err = s.repo.List(ctx, tnt, widgetID, first, after)
		return err
	})
	return runs, page, count, err
}

func (s *Service) Logs(ctx context.Context, widgetID, id string, tail int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return "", err
	}
	if tail < 1 || tail > MaxTailLines {
		return "", fmt.Errorf("tailLines must be between 1 and %d", MaxTailLines)
	}
	if uuid.Validate(widgetID) != nil || uuid.Validate(id) != nil {
		return "", fmt.Errorf("invalid widget/execution ID")
	}
	var run *Run
	err = s.transaction(ctx, func(ctx context.Context) error {
		if _, err := s.widgets.GetByID(ctx, widgetID); err != nil {
			return err
		}
		var err error
		run, err = s.repo.Get(ctx, tnt, widgetID, id)
		return err
	})
	if err != nil {
		return "", err
	}
	output := run.Output
	if s.logs != nil {
		live, err := s.logs.ReadLogs(ctx, tnt, widgetID, id, tail)
		if err == nil && live != "" {
			output = live
		}
		if err != nil && output == "" {
			return "", fmt.Errorf("execution logs temporarily unavailable")
		}
	}
	if output == "" {
		output = "No logs retained for this execution."
	}
	return tailOutput(Redact(output), tail), nil
}

// Start is a lifecycle-owned blocking worker. Call go service.Start(ctx) and
// cancel ctx on shutdown. Each pass and every external call have deadlines.
func (s *Service) Start(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
			logger.C(ctx).Warn("widget execution reconciliation temporarily unavailable")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) Reconcile(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var runs []*Run
	if err := s.transaction(ctx, func(ctx context.Context) error { var err error; runs, err = s.repo.Pending(ctx, 50); return err }); err != nil {
		return err
	}
	for _, run := range runs {
		if err := ctx.Err(); err != nil {
			return err
		}
		runCtx, cancel := context.WithTimeout(tenant.SaveToContext(ctx, run.TenantID), 5*time.Second)
		err := s.reconcileRun(runCtx, run)
		cancel()
		if err != nil {
			logger.C(ctx).Debug("could not reconcile widget execution; will retry")
			// Rotate unavailable runs too; otherwise a broken oldest batch can
			// permanently starve new executions from the bounded pending scan.
			heartbeatCtx, heartbeatCancel := context.WithTimeout(ctx, time.Second)
			_ = s.transaction(heartbeatCtx, func(ctx context.Context) error { return s.repo.Touch(ctx, run) })
			heartbeatCancel()
		}
	}
	return nil
}

func (s *Service) reconcileRun(ctx context.Context, run *Run) error {
	previousStatus := run.Status
	// DB ownership is checked before ANY cluster read, including the worker.
	if err := s.transaction(ctx, func(ctx context.Context) error { _, err := s.widgets.GetByID(ctx, run.WidgetID); return err }); err != nil {
		return err
	}
	if run.Status == "QUEUED" {
		if err := s.submit(ctx, run); err != nil {
			return err
		}
		if run.Status == "SUPERSEDED" || run.Status == "FAILED" {
			now := time.Now().UTC()
			run.FinishedAt = &now
			run.UpdatedAt = now
			return s.transaction(ctx, func(ctx context.Context) error { return s.repo.Save(ctx, run) })
		}
	}
	app, appErr := s.scheduler.GetApplication(ctx, run.WidgetID)
	if appErr == nil && app != nil {
		status, message := statusFor(run, app)
		run.Status, run.Message = status, message
	} else if kubeerrors.IsNotFound(appErr) && time.Since(run.CreatedAt) > 20*time.Minute && run.Status != "READY" {
		run.Status, run.Message = "FAILED", "Execution timed out while waiting for Kubernetes"
	} else {
		if appErr == nil {
			return fmt.Errorf("application is unavailable")
		}
		return appErr
	}
	if run.Status == "QUEUED" && app != nil && app.RunID == run.ID && app.ObservedRunID != run.ID {
		// The controller has not observed the submitted spec yet.
		if run.SubmittedAt != nil && time.Since(*run.SubmittedAt) > 20*time.Minute {
			run.Status, run.Message = "FAILED", "Controller did not observe execution within 20 minutes"
		}
	}
	if s.logs != nil {
		logCtx, logCancel := context.WithTimeout(ctx, 2*time.Second)
		if output, err := s.logs.ReadLogs(logCtx, run.TenantID, run.WidgetID, run.ID, MaxTailLines); err == nil && output != "" {
			run.Output = tailOutput(Redact(output), MaxTailLines)
		}
		logCancel()
	}
	now := time.Now().UTC()
	run.UpdatedAt = now
	if run.Status == "READY" || run.Status == "FAILED" || run.Status == "SUPERSEDED" {
		if run.FinishedAt == nil || previousStatus != run.Status {
			run.FinishedAt = &now
		}
	}
	return s.transaction(ctx, func(ctx context.Context) error { return s.repo.Save(ctx, run) })
}

func statusFor(run *Run, app *k8s.Application) (string, string) {
	if app.RunID != run.ID {
		return "SUPERSEDED", "Replaced by a newer deployment execution"
	}
	if app.ObservedRunID != run.ID {
		return "QUEUED", "Waiting for controller"
	}
	switch app.Phase {
	case "Initial", "Code Obtained", "Build Started":
		return "BUILDING", "Building widget image"
	case "Build Ready", "Deployment Started":
		return "DEPLOYING", "Deploying widget workload"
	case "Deployment Ready":
		return "READY", "Deployment ready; JavaScript completion is not tracked"
	case "Error":
		return "FAILED", tailOutput(Redact(app.Message), 10)
	default:
		return "QUEUED", "Waiting for controller"
	}
}

func tailOutput(output string, lines int) string {
	parts := strings.Split(output, "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	output = strings.Join(parts, "\n")
	if len(output) > MaxLogBytes {
		output = output[len(output)-MaxLogBytes:]
	}
	return strings.ToValidUTF8(output, "")
}
