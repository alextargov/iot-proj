package domain

import (
	"context"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
)

// Notification configuration can contain webhook credentials, including custom
// authorization headers and token-bearing URLs. Do not selectively redact just
// known key names: keep opaque configuration hidden from read-only members.
func (r *RootResolver) AlertNotification() graphql.AlertNotificationResolver {
	return &alertNotificationResolver{}
}

type alertNotificationResolver struct{}

func (r *alertNotificationResolver) Config(ctx context.Context, obj *graphql.AlertNotification) (string, error) {
	if obj == nil || workspace.RequireRole(ctx, model.RoleOperator) != nil {
		return "{}", nil
	}
	return obj.Config, nil
}

func (r *RootResolver) RuleAction() graphql.RuleActionResolver { return &ruleActionResolver{} }

type ruleActionResolver struct{}

func (r *ruleActionResolver) NotificationConfig(ctx context.Context, obj *graphql.RuleAction) (*string, error) {
	if obj == nil || workspace.RequireRole(ctx, model.RoleOperator) != nil {
		return nil, nil
	}
	return obj.NotificationConfig, nil
}
