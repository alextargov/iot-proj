package devicetools

import (
	"context"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
)

// Authorize is defense-in-depth for GraphQL entrypoints, including direct calls
// outside gqlgen. Workspace membership is resolved by existing auth middleware.
func Authorize(ctx context.Context, write bool) error {
	minimum := model.RoleViewer
	if write {
		minimum = model.RoleOperator
	}
	return workspace.RequireRole(ctx, minimum)
}
