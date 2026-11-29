package widget

import (
	"context"
	"fmt"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/k8s"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/pagination"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
)

type WidgetConverter interface {
	InputFromGraphQL(in graphql.WidgetInput) model.WidgetInput
	MultipleToGraphQL(in []*model.Widget) []*graphql.Widget
	ToGraphQL(in *model.Widget) *graphql.Widget
}

type WidgetSvc interface {
	ListAll(ctx context.Context) ([]*model.Widget, error)
	ListPage(ctx context.Context, pageSize int, cursor string) ([]*model.Widget, *pagination.Page, int, error)
	Create(ctx context.Context, widget model.WidgetInput) (string, error)
	Update(ctx context.Context, id string, widget model.WidgetInput) error
	Clone(ctx context.Context, id string) (string, error)
	Delete(ctx context.Context, id string) error
	GetByID(ctx context.Context, id string) (*model.Widget, error)
	UpdateLastExecuted(ctx context.Context, id string) (time.Time, error)
}

type HostSvc interface {
	GetByWidgetID(ctx context.Context, id string) (*model.Host, error)
	DeleteByWidgetID(ctx context.Context, widgetID string) error
}

type HostConv interface {
	ToGraphQL(in *model.Host) *graphql.Host
}

// CronScheduler defines the interface for widget cron scheduling
type CronScheduler interface {
	AddJob(ctx context.Context, w *model.Widget) error
	RemoveJob(ctx context.Context, widgetID string)
}

type ExecutionService interface {
	Trigger(ctx context.Context, widgetID, trigger string, app *k8s.Application) (*model.Widget, error)
}

type Resolver struct {
	transact        persistence.Transactioner
	widgetSvc       WidgetSvc
	hostSvc         HostSvc
	widgetConverter WidgetConverter
	scheduler       k8s.Scheduler
	cronScheduler   CronScheduler
	executions      ExecutionService
}

func (r *Resolver) SetExecutionService(service ExecutionService) { r.executions = service }
func (r *Resolver) SetHostService(service HostSvc)               { r.hostSvc = service }

func (r *Resolver) scheduleExecution(ctx context.Context, application *k8s.Application) error {
	if r.executions != nil {
		_, err := r.executions.Trigger(ctx, application.WidgetID, "UPDATE", application)
		return err
	}
	_, err := r.scheduler.Schedule(ctx, application)
	return err
}

func NewResolver(transact persistence.Transactioner, widgetSvc WidgetSvc, widgetConverter WidgetConverter, scheduler k8s.Scheduler, cronScheduler CronScheduler) *Resolver {
	return &Resolver{
		transact:        transact,
		widgetSvc:       widgetSvc,
		widgetConverter: widgetConverter,
		scheduler:       scheduler,
		cronScheduler:   cronScheduler,
	}
}

// loadLegacySource never lets a stale CR overwrite stored source, including an
// unfinished save with only a workspace. Read fallback does not mutate the DB.
func (r *Resolver) loadLegacySource(ctx context.Context, id string, widget *model.Widget) error {
	if widget.Code != "" || widget.Workspace != "" {
		return nil
	}
	if r.scheduler == nil {
		return fmt.Errorf("widget has no Application source")
	}
	app, err := r.scheduler.GetApplication(ctx, id)
	if err != nil {
		return fmt.Errorf("cannot load widget source: %w", err)
	}
	if app == nil {
		return fmt.Errorf("widget has no Application source")
	}
	widget.Code, widget.Workspace = app.SourceCode, app.Workspace
	return nil
}

func (r *Resolver) Widgets(ctx context.Context) ([]*graphql.Widget, error) {
	tx, err := r.transact.Begin()
	if err != nil {
		return nil, err
	}
	defer r.transact.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)

	widgets, err := r.widgetSvc.ListAll(ctx)
	if err != nil {
		return nil, err
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	return r.widgetConverter.MultipleToGraphQL(widgets), nil
}

func (r *Resolver) WidgetsPage(ctx context.Context, first *int, after *string) (*graphql.WidgetPage, error) {
	tx, err := r.transact.Begin()
	if err != nil {
		return nil, err
	}
	defer r.transact.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)

	pageSize := 20
	if first != nil {
		pageSize = *first
	}

	cursor := ""
	if after != nil {
		cursor = *after
	}

	widgets, page, totalCount, err := r.widgetSvc.ListPage(ctx, pageSize, cursor)
	if err != nil {
		return nil, err
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	return &graphql.WidgetPage{
		Data:       r.widgetConverter.MultipleToGraphQL(widgets),
		TotalCount: totalCount,
		PageInfo: &graphql.PageInfo{
			StartCursor: page.StartCursor,
			EndCursor:   page.EndCursor,
			HasNextPage: page.HasNextPage,
		},
	}, nil
}

func (r *Resolver) Widget(ctx context.Context, id string) (*graphql.Widget, error) {
	tx, err := r.transact.Begin()
	if err != nil {
		return nil, err
	}
	defer r.transact.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)

	widget, err := r.widgetSvc.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	// Only legacy rows need a cluster read. Missing CRs and unavailable clusters
	// must not prevent opening an unfinished or database-only widget.
	if appErr := r.loadLegacySource(ctx, id, widget); appErr != nil {
		logger.C(ctx).Warnf("could not load Application CR for widget %s: %v", id, appErr)
	}

	return r.widgetConverter.ToGraphQL(widget), nil
}

func (r *Resolver) CreateWidget(ctx context.Context, input graphql.WidgetInput) (*graphql.Widget, error) {
	tx, err := r.transact.Begin()
	if err != nil {
		return nil, err
	}
	defer r.transact.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)

	convertedIn := r.widgetConverter.InputFromGraphQL(input)

	id, err := r.widgetSvc.Create(ctx, convertedIn)
	if err != nil {
		return nil, err
	}

	widget, err := r.widgetSvc.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	application := &k8s.Application{
		WidgetID:   id,
		SourceCode: convertedIn.Code,
		Workspace:  convertedIn.Workspace,
	}

	if err = r.scheduleExecution(ctx, application); err != nil {
		logger.C(ctx).Errorf("error while scheduling Application for widget %s: %v", id, err)
		// The widget was created successfully; the Application CR will be
		// reconciled once the cluster is reachable.
	}

	if r.cronScheduler != nil && widget.Schedule != nil && widget.Status == model.DeviceStatusActive {
		if err := r.cronScheduler.AddJob(ctx, widget); err != nil {
			logger.C(ctx).Errorf("error while adding a cron scheduler job: %v", err)
			// The widget was created successfully, cron job can be added later
		}
	}

	return r.widgetConverter.ToGraphQL(widget), nil
}

func (r *Resolver) UpdateWidget(ctx context.Context, id string, input graphql.WidgetInput) (*graphql.Widget, error) {
	tx, err := r.transact.Begin()
	if err != nil {
		return nil, err
	}
	defer r.transact.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)

	convertedIn := r.widgetConverter.InputFromGraphQL(input)

	if err = r.widgetSvc.Update(ctx, id, convertedIn); err != nil {
		return nil, err
	}

	widget, err := r.widgetSvc.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	application := &k8s.Application{
		WidgetID:   id,
		SourceCode: convertedIn.Code,
		Workspace:  convertedIn.Workspace,
	}

	if err = r.scheduleExecution(ctx, application); err != nil {
		logger.C(ctx).Errorf("error while scheduling Application for updated widget %s: %v", id, err)
		// The widget was updated successfully; the Application CR will be
		// reconciled once the cluster is reachable.
	}

	// Refresh the cron job so schedule/status changes take effect.
	if r.cronScheduler != nil {
		r.cronScheduler.RemoveJob(ctx, id)
		if widget.Schedule != nil && widget.Status == model.DeviceStatusActive {
			if err := r.cronScheduler.AddJob(ctx, widget); err != nil {
				logger.C(ctx).Errorf("error while adding a cron scheduler job: %v", err)
			}
		}
	}

	return r.widgetConverter.ToGraphQL(widget), nil
}

func (r *Resolver) CloneWidget(ctx context.Context, id string) (*graphql.Widget, error) {
	tx, err := r.transact.Begin()
	if err != nil {
		return nil, err
	}
	defer r.transact.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)

	newID, err := r.widgetSvc.Clone(ctx, id)
	if err != nil {
		return nil, err
	}

	widget, err := r.widgetSvc.GetByID(ctx, newID)
	if err != nil {
		return nil, err
	}

	// Clone already copies database source. For a legacy source widget only,
	// carry the CR fallback into the clone's row before committing the save.
	if widget.Code == "" && widget.Workspace == "" {
		if appErr := r.loadLegacySource(ctx, id, widget); appErr != nil {
			logger.C(ctx).Warnf("could not load source Application CR for widget %s: %v", id, appErr)
		} else if widget.Code != "" || widget.Workspace != "" {
			if err := r.widgetSvc.Update(ctx, newID, model.WidgetInput{
				Name:        widget.Name,
				Description: widget.Description,
				Status:      widget.Status,
				Code:        widget.Code,
				Workspace:   widget.Workspace,
				DeviceIDs:   widget.DeviceIDs,
				Schedule:    widget.Schedule,
			}); err != nil {
				return nil, err
			}
		}
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	application := &k8s.Application{
		WidgetID:   newID,
		SourceCode: widget.Code,
		Workspace:  widget.Workspace,
	}

	if err = r.scheduleExecution(ctx, application); err != nil {
		logger.C(ctx).Errorf("error while scheduling Application for cloned widget %s: %v", newID, err)
		// The widget was cloned successfully; the Application CR will be
		// reconciled once the cluster is reachable.
	}

	if r.cronScheduler != nil && widget.Schedule != nil && widget.Status == model.DeviceStatusActive {
		if err := r.cronScheduler.AddJob(ctx, widget); err != nil {
			logger.C(ctx).Errorf("error while adding a cron scheduler job: %v", err)
		}
	}

	return r.widgetConverter.ToGraphQL(widget), nil
}

// RunWidget triggers an immediate, on-demand execution of a widget regardless
// of its schedule. It (re)applies the widget's Application CR — bumping its
// generation so the controller re-runs the build/deploy pipeline — then records
// the run time, mirroring what the cron scheduler does on a scheduled tick.
func (r *Resolver) RunWidget(ctx context.Context, id string) (*graphql.Widget, error) {
	if r.executions != nil {
		widget, err := r.executions.Trigger(ctx, id, "MANUAL", nil)
		if err != nil {
			return nil, err
		}
		result := r.widgetConverter.ToGraphQL(widget)
		result.Code, result.Workspace = widget.Code, widget.Workspace
		return result, nil
	}
	tx, err := r.transact.Begin()
	if err != nil {
		return nil, err
	}
	defer r.transact.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)

	// Loads the widget within the tenant scope (service enforces tenancy).
	widget, err := r.widgetSvc.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if err := r.loadLegacySource(ctx, id, widget); err != nil {
		return nil, err
	}

	application := &k8s.Application{
		WidgetID:   id,
		SourceCode: widget.Code,
		Workspace:  widget.Workspace,
	}

	// Unlike create/update/clone (where a scheduling failure is non-fatal
	// because the CR converges later), an explicit "run now" must report
	// whether the run was actually triggered. Trigger the run *before*
	// stamping the timestamp so a scheduling failure does not leave a
	// persisted last-executed time.
	if _, err = r.scheduler.Schedule(ctx, application); err != nil {
		logger.C(ctx).Errorf("error while triggering run for widget %s: %v", id, err)
		return nil, err
	}

	// Persist the last-executed time inside the still-open transaction, then
	// commit, so the timestamp we return is the one that was actually written.
	executedAt, err := r.widgetSvc.UpdateLastExecuted(ctx, id)
	if err != nil {
		return nil, err
	}

	if err = tx.Commit(); err != nil {
		return nil, err
	}

	widget.LastExecutedAt = &executedAt
	return r.widgetConverter.ToGraphQL(widget), nil
}

func (r *Resolver) DeleteWidget(ctx context.Context, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := persistence.BeginContext(ctx, r.transact)
	if err != nil {
		return "", err
	}
	defer r.transact.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)
	// Validate ownership before deleting hosts or touching a cluster resource.
	if _, err := r.widgetSvc.GetByID(ctx, id); err != nil {
		return "", err
	}
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return "", err
	}
	// Serialize deletion with execution submissions before touching Kubernetes.
	// Keep the widget lock through commit so a queued worker either submits
	// before cleanup, or observes the deleted row without recreating the CR.
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '2s'`); err != nil {
		return "", err
	}
	var lockedID string
	if err := tx.GetContext(ctx, &lockedID, `SELECT id FROM widgets WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, id, tnt); err != nil {
		return "", err
	}

	if r.hostSvc != nil {
		if err := r.hostSvc.DeleteByWidgetID(ctx, id); err != nil {
			return "", err
		}
	}
	if deleter, ok := r.scheduler.(interface {
		DeleteApplication(context.Context, string) error
	}); ok {
		if err := deleter.DeleteApplication(ctx, id); err != nil {
			return "", err
		}
	}

	if err := r.widgetSvc.Delete(ctx, id); err != nil {
		return "", err
	}

	err = tx.Commit()
	if err != nil {
		return "", err
	}

	if r.cronScheduler != nil {
		r.cronScheduler.RemoveJob(ctx, id)
	}

	return id, nil
}
