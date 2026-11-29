package domain

import (
	"context"

	gqlgen "github.com/99designs/gqlgen/graphql"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
)

// NewHasRoleDirective enforces workspace roles for resource operations. Global
// user administration NEVER derives privilege from an organization membership.
func NewHasRoleDirective() func(ctx context.Context, obj any, next gqlgen.Resolver, minimum graphql.Role) (any, error) {
	return func(ctx context.Context, obj any, next gqlgen.Resolver, minimum graphql.Role) (any, error) {
		field := gqlgen.GetFieldContext(ctx)
		if field != nil && globalRoleField(field.Field.Name) {
			if err := requireGlobalRole(ctx, model.Role(minimum)); err != nil {
				return nil, err
			}
		} else {
			if err := workspace.RequireRole(ctx, model.Role(minimum)); err != nil {
				return nil, err
			}
		}

		return next(ctx)
	}
}

// Organization membership management uses workspace roles plus target-specific
// ADMIN/owner checks in the organization domain. Only creating an organization
// is global, because it has no existing workspace membership to authorize it.
func globalRoleField(name string) bool {
	switch name {
	case "users", "updateUserRole", "createOrganization":
		return true
	default:
		return false
	}
}

func requireGlobalRole(ctx context.Context, minimum model.Role) error {
	u, err := workspace.CurrentUser(ctx)
	if err != nil {
		return err
	}
	if !minimum.IsValid() || !u.Role.IsValid() || !u.Role.AtLeast(minimum) {
		return apperrors.NewUnauthorizedError("insufficient global role")
	}
	return nil
}

// NewHasGlobalRoleDirective is available for future explicitly global fields.
func NewHasGlobalRoleDirective() func(context.Context, any, gqlgen.Resolver, graphql.Role) (any, error) {
	return func(ctx context.Context, obj any, next gqlgen.Resolver, minimum graphql.Role) (any, error) {
		if err := requireGlobalRole(ctx, model.Role(minimum)); err != nil {
			return nil, err
		}
		return next(ctx)
	}
}
