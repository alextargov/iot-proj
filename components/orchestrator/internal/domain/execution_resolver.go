package domain

import (
	"context"
	"fmt"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/execution"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
)

// ExecutionService lets main wire the concrete cron scheduler without widening
// RootResolver's existing CronScheduler constructor interface.
func (r *RootResolver) ExecutionService() *execution.Service { return r.executions }

// StartExecutions is blocking; main should call go root.StartExecutions(ctx).
func (r *RootResolver) StartExecutions(ctx context.Context) {
	if r.executions != nil {
		r.executions.Start(ctx)
	}
}

func (r *queryResolver) WidgetExecutions(ctx context.Context, widgetID string, first *int, after *string) (*graphql.WidgetExecutionPage, error) {
	if r.executions == nil {
		return nil, fmt.Errorf("widget execution service is unavailable")
	}
	limit := 20
	if first != nil {
		limit = *first
	}
	cursor := ""
	if after != nil {
		cursor = *after
	}
	runs, page, count, err := r.executions.List(ctx, widgetID, limit, cursor)
	if err != nil {
		return nil, err
	}
	items := make([]*graphql.WidgetExecution, 0, len(runs))
	for _, run := range runs {
		item := &graphql.WidgetExecution{ID: run.ID, WidgetID: run.WidgetID, Status: graphql.WidgetExecutionStatus(run.Status), Trigger: graphql.WidgetExecutionTrigger(run.Trigger), CreatedAt: graphql.Timestamp(run.CreatedAt), UpdatedAt: graphql.Timestamp(run.UpdatedAt), Message: run.Message}
		if run.FinishedAt != nil {
			at := graphql.Timestamp(*run.FinishedAt)
			item.FinishedAt = &at
		}
		items = append(items, item)
	}
	return &graphql.WidgetExecutionPage{Data: items, TotalCount: count, PageInfo: &graphql.PageInfo{StartCursor: page.StartCursor, EndCursor: page.EndCursor, HasNextPage: page.HasNextPage}}, nil
}

func (r *queryResolver) WidgetExecutionLogs(ctx context.Context, widgetID, executionID string, tailLines *int) (string, error) {
	if r.executions == nil {
		return "", fmt.Errorf("widget execution service is unavailable")
	}
	tail := 200
	if tailLines != nil {
		tail = *tailLines
	}
	return r.executions.Logs(ctx, widgetID, executionID, tail)
}
