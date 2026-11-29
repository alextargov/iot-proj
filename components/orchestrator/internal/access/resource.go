package access

import (
	"context"
	"fmt"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
)

// Require checks relationships before an ID-only repository operation. Table
// names are fixed by the server, never supplied by a GraphQL/REST client.
func Require(ctx context.Context, resource, id string) error {
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return err
	}
	return RequireTenant(ctx, resource, id, tnt)
}

func RequireTenant(ctx context.Context, resource, id, tenantID string) error {
	tables := map[string]string{"Device": "devices", "DataModel": "data_models", "Widget": "widgets", "Integration": "integrations"}
	table, ok := tables[resource]
	if !ok {
		return fmt.Errorf("unsupported resource type")
	}
	persist, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	var exists bool
	if err := persist.GetContext(ctx, &exists, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE id = $1 AND tenant_id = $2)", id, tenantID); err != nil {
		return err
	}
	if !exists {
		return apperrors.NewUnauthorizedError("resource does not belong to selected workspace")
	}
	return nil
}
