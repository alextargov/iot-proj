// Package workspace separates authenticated user identity from resource tenancy.
package workspace

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/user"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
)

const Header = "X-Workspace-ID"
const MaxWorkspaces = 1000

// Resolve is the transport-facing name for Select. It uses the caller's tx.
func Resolve(ctx context.Context, u *model.User, workspaceID string) (*Workspace, error) {
	return Select(ctx, u, workspaceID)
}

func WithWorkspace(ctx context.Context, u *model.User, w *Workspace) context.Context {
	return Attach(ctx, u, w)
}

type Workspace struct {
	ID         string     `db:"id"`
	Name       string     `db:"name"`
	Role       model.Role `db:"role"`
	IsPersonal bool       `db:"is_personal"`
}

type contextKey struct{}

// CurrentUser never derives identity from tenant_id: that may be an organization.
func CurrentUser(ctx context.Context) (*model.User, error) {
	u, ok := ctx.Value(user.UserContextKey).(*model.User)
	if !ok || u == nil || u.ID == "" {
		return nil, apperrors.NewUnauthorizedError("authentication required")
	}
	return u, nil
}

// FromContext returns a copy so callers cannot mutate an authenticated scope.
func FromContext(ctx context.Context) (*Workspace, bool) {
	w, ok := ctx.Value(contextKey{}).(Workspace)
	if !ok {
		return nil, false
	}
	return &w, true
}

// Attach preserves global user role while overriding resource tenant and role.
func Attach(ctx context.Context, u *model.User, w *Workspace) context.Context {
	ctx = context.WithValue(ctx, user.UserContextKey, u)
	ctx = context.WithValue(ctx, contextKey{}, *w)
	return tenant.SaveToContext(ctx, w.ID)
}

// Select requires a verified user and, for teams, a fresh database membership.
// Call within the authentication transaction on EVERY HTTP request. A user's
// global ADMIN role does not bypass membership, or a workspace VIEWER role.
func Select(ctx context.Context, u *model.User, requestedID string) (*Workspace, error) {
	if u == nil || u.ID == "" || !u.Role.IsValid() {
		return nil, apperrors.NewUnauthorizedError("authentication required")
	}
	id := strings.TrimSpace(requestedID)
	if id != "" {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed == uuid.Nil {
			return nil, apperrors.NewInvalidDataError("invalid workspace id")
		}
		id = parsed.String()
	}
	if id == "" || id == u.ID {
		return &Workspace{ID: u.ID, Name: "Personal", Role: u.Role, IsPersonal: true}, nil
	}
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	var w Workspace
	err = db.GetContext(ctx, &w, `SELECT o.id, o.name, m.role, false AS is_personal
		FROM organizations o JOIN organization_members m ON m.organization_id = o.id
		WHERE o.id = $1 AND m.user_id = $2`, id, u.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperrors.NewUnauthorizedError("workspace membership required")
	}
	if err != nil {
		return nil, err
	}
	if !w.Role.IsValid() {
		return nil, apperrors.NewUnauthorizedError("invalid workspace role")
	}
	return &w, nil
}

func List(ctx context.Context) ([]*Workspace, error) {
	u, err := CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*Workspace, 0)
	err = db.SelectContext(ctx, &items, `SELECT o.id, o.name, m.role, false AS is_personal
		FROM organizations o JOIN organization_members m ON m.organization_id = o.id
		WHERE m.user_id = $1 ORDER BY o.name, o.id LIMIT $2`, u.ID, MaxWorkspaces)
	if err != nil {
		return nil, err
	}
	for _, w := range items {
		if !w.Role.IsValid() {
			return nil, apperrors.NewUnauthorizedError("invalid workspace role")
		}
	}
	return append([]*Workspace{{ID: u.ID, Name: "Personal", Role: u.Role, IsPersonal: true}}, items...), nil
}

// EffectiveRole fails closed if tenant was changed without a verified selection.
// Legacy personal contexts retain their global role and UUID tenancy.
func EffectiveRole(ctx context.Context) (model.Role, error) {
	u, err := CurrentUser(ctx)
	if err != nil {
		return "", err
	}
	id, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return "", err
	}
	if w, ok := FromContext(ctx); ok {
		if w.ID != id || (w.IsPersonal && w.ID != u.ID) || !w.Role.IsValid() {
			return "", apperrors.NewUnauthorizedError("invalid workspace context")
		}
		return w.Role, nil
	}
	if id != u.ID || !u.Role.IsValid() {
		return "", apperrors.NewUnauthorizedError("workspace selection required")
	}
	return u.Role, nil
}

func RequireRole(ctx context.Context, minimum model.Role) error {
	role, err := EffectiveRole(ctx)
	if err != nil {
		return err
	}
	if !minimum.IsValid() || !role.AtLeast(minimum) {
		return apperrors.NewUnauthorizedError("insufficient workspace role")
	}
	return nil
}

// Revalidate refreshes long-lived WebSocket contexts. Call before each operation
// and before each subscription delivery, not only at connection-init. It also
// reloads the global role so personal privilege revocation takes effect.
func Revalidate(ctx context.Context, db persistence.Transactioner) (context.Context, error) {
	u, err := CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer db.RollbackUnlessCommitted(ctx, tx)
	txCtx := persistence.SaveToContext(ctx, tx)
	var fresh model.User
	err = tx.GetContext(txCtx, &fresh, `SELECT id, username, role FROM users WHERE id = $1`, u.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperrors.NewUnauthorizedError("authentication required")
	}
	if err != nil {
		return nil, err
	}
	w, err := Select(txCtx, &fresh, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return Attach(ctx, &fresh, w), nil
}
