package domain

import (
	"context"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/user"
	authmiddleware "github.com/alextargov/iot-proj/components/orchestrator/internal/middlewares/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
)

// A WebSocket can outlive both membership and device ownership. Check them at
// subscription start, periodically while idle, and before forwarding each event.
func (r *RootResolver) authorizeSubscription(ctx context.Context, deviceID string) error {
	if authmiddleware.SessionExpired(ctx) {
		return apperrors.NewUnauthorizedError("session expired")
	}
	actor, ok := ctx.Value(user.UserContextKey).(*model.User)
	if !ok || actor == nil {
		return apperrors.NewUnauthorizedError("authentication required")
	}
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := persistence.BeginContext(ctx, r.persistence)
	if err != nil {
		return err
	}
	defer r.persistence.RollbackUnlessCommitted(ctx, tx)
	ctx = persistence.SaveToContext(ctx, tx)
	var allowed bool
	if err := tx.GetContext(ctx, &allowed, `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, actor.ID); err != nil {
		return err
	}
	if !allowed {
		return apperrors.NewUnauthorizedError("authentication required")
	}
	if tnt != actor.ID {
		if err := tx.GetContext(ctx, &allowed, `SELECT EXISTS(SELECT 1 FROM organization_members WHERE organization_id = $1 AND user_id = $2 AND role IN ('ADMIN','OPERATOR','VIEWER'))`, tnt, actor.ID); err != nil {
			return err
		}
		if !allowed {
			return apperrors.NewUnauthorizedError("workspace access denied")
		}
	}
	if deviceID != "" {
		if err := tx.GetContext(ctx, &allowed, `SELECT EXISTS(SELECT 1 FROM devices WHERE id = $1 AND tenant_id = $2)`, deviceID, tnt); err != nil {
			return err
		}
		if !allowed {
			return apperrors.NewUnauthorizedError("device access denied")
		}
	}
	return tx.Commit()
}
