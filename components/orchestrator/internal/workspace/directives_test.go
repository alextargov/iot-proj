package workspace_test

import (
	"context"
	"testing"

	gqlgen "github.com/99designs/gqlgen/graphql"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestDirectiveSeparatesWorkspaceAndGlobalPrivileges(t *testing.T) {
	for _, tc := range []struct {
		name    string
		field   string
		global  model.Role
		team    model.Role
		minimum graphql.Role
		allowed bool
	}{
		{"global admin team viewer cannot write", "createDevice", model.RoleAdmin, model.RoleViewer, graphql.RoleOperator, false},
		{"global viewer team operator can write", "createDevice", model.RoleViewer, model.RoleOperator, graphql.RoleOperator, true},
		{"team admin cannot list all users", "users", model.RoleViewer, model.RoleAdmin, graphql.RoleAdmin, false},
		{"team admin cannot promote users", "updateUserRole", model.RoleViewer, model.RoleAdmin, graphql.RoleAdmin, false},
		{"global admin retains user management", "updateUserRole", model.RoleAdmin, model.RoleViewer, graphql.RoleAdmin, true},
		{"team viewer cannot read admin audit", "auditLogs", model.RoleAdmin, model.RoleViewer, graphql.RoleAdmin, false},
		{"team admin can read workspace audit", "auditLogsForResource", model.RoleViewer, model.RoleAdmin, graphql.RoleAdmin, true},
		{"team admin passes membership directive but still needs target object checks", "addOrganizationMember", model.RoleViewer, model.RoleAdmin, graphql.RoleAdmin, true},
		{"team admin cannot bypass global organization creation gate", "createOrganization", model.RoleViewer, model.RoleAdmin, graphql.RoleOperator, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := workspace.Attach(context.Background(), &model.User{ID: "11111111-1111-4111-8111-111111111111", Role: tc.global}, &workspace.Workspace{ID: "22222222-2222-4222-8222-222222222222", Role: tc.team})
			ctx = gqlgen.WithFieldContext(ctx, &gqlgen.FieldContext{Field: gqlgen.CollectedField{Field: &ast.Field{Name: tc.field, Alias: "unrelatedAlias"}}})
			called := false
			_, err := domain.NewHasRoleDirective()(ctx, nil, func(context.Context) (any, error) { called = true; return true, nil }, tc.minimum)
			require.Equal(t, tc.allowed, called)
			if tc.allowed {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}
