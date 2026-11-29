package workspace

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/stretchr/testify/require"
)

const userID = "11111111-1111-4111-8111-111111111111"
const orgID = "22222222-2222-4222-8222-222222222222"
const otherUserID = "33333333-3333-4333-8333-333333333333"

type workspaceDB struct {
	persistence.PersistenceTx
	member   bool
	role     model.Role
	userRole model.Role
	calls    int
	commits  int
}

func (d *workspaceDB) GetContext(ctx context.Context, dest any, query string, args ...any) error {
	d.calls++
	if strings.Contains(query, "FROM users") {
		*dest.(*model.User) = model.User{ID: userID, Username: "alice", Role: d.userRole}
		return nil
	}
	if args[0] != orgID || args[1] != userID || !d.member {
		return sql.ErrNoRows
	}
	*dest.(*Workspace) = Workspace{ID: orgID, Name: "Team", Role: d.role}
	return nil
}
func (d *workspaceDB) SelectContext(ctx context.Context, dest any, query string, args ...any) error {
	if args[0] != userID || args[1] != MaxWorkspaces || !strings.Contains(query, "WHERE m.user_id = $1") {
		return apperrors.NewInvalidDataError("unscoped workspace list")
	}
	*dest.(*[]*Workspace) = []*Workspace{}
	if d.member {
		*dest.(*[]*Workspace) = []*Workspace{{ID: orgID, Name: "Team", Role: d.role}}
	}
	return nil
}
func (d *workspaceDB) Commit() error { d.commits++; return nil }

type transactioner struct {
	persistence.Transactioner
	tx *workspaceDB
}

func (d transactioner) Begin() (persistence.PersistenceTx, error) { return d.tx, nil }
func (d transactioner) RollbackUnlessCommitted(context.Context, persistence.PersistenceTx) bool {
	return false
}

func TestLegacyPersonalWorkspaceNeverMovesData(t *testing.T) {
	u := &model.User{ID: userID, Role: model.RoleOperator}
	legacy := tenant.SaveToContext(context.WithValue(context.Background(), "user", u), u.ID)
	require.NoError(t, RequireRole(legacy, model.RoleOperator), "legacy personal context retains global role")
	for _, requested := range []string{"", userID} {
		w, err := Resolve(context.Background(), u, requested)
		require.NoError(t, err)
		require.Equal(t, userID, w.ID)
		require.True(t, w.IsPersonal)
		ctx := Attach(context.Background(), u, w)
		id, err := tenant.LoadFromContext(ctx)
		require.NoError(t, err)
		require.Equal(t, userID, id)
		require.NoError(t, RequireRole(ctx, model.RoleOperator))
	}
}

func TestWorkspaceMembershipRecheckedAndDoesNotExposePersonalTenants(t *testing.T) {
	db := &workspaceDB{member: true, role: model.RoleViewer}
	ctx := persistence.SaveToContext(context.Background(), db)
	u := &model.User{ID: userID, Role: model.RoleAdmin}
	w, err := Resolve(ctx, u, orgID)
	require.NoError(t, err)
	require.Equal(t, model.RoleViewer, w.Role)
	selected := Attach(ctx, u, w)
	require.Error(t, RequireRole(selected, model.RoleOperator), "global ADMIN must not override team VIEWER")
	current, err := CurrentUser(selected)
	require.NoError(t, err)
	require.Equal(t, model.RoleAdmin, current.Role, "global identity remains unchanged")
	_, err = Resolve(ctx, u, otherUserID)
	require.Equal(t, apperrors.Unauthorized, apperrors.ErrorCode(err))
	db.member = false
	_, err = Resolve(ctx, u, orgID)
	require.Equal(t, apperrors.Unauthorized, apperrors.ErrorCode(err))
	require.Equal(t, 3, db.calls)
}

func TestOperatorMembershipOverridesGlobalViewer(t *testing.T) {
	db := &workspaceDB{member: true, role: model.RoleOperator}
	u := &model.User{ID: userID, Role: model.RoleViewer}
	w, err := Resolve(persistence.SaveToContext(context.Background(), db), u, orgID)
	require.NoError(t, err)
	require.NoError(t, RequireRole(Attach(context.Background(), u, w), model.RoleOperator))
}

func TestInvalidIDsAndRolesFailClosed(t *testing.T) {
	u := &model.User{ID: userID, Role: model.RoleAdmin}
	for _, id := range []string{"bogus", "00000000-0000-0000-0000-000000000000"} {
		_, err := Resolve(context.Background(), u, id)
		require.Equal(t, apperrors.InvalidData, apperrors.ErrorCode(err))
	}
	db := &workspaceDB{member: true, role: model.Role("INVALID")}
	_, err := Resolve(persistence.SaveToContext(context.Background(), db), u, orgID)
	require.Equal(t, apperrors.Unauthorized, apperrors.ErrorCode(err))
	ctx := context.WithValue(context.Background(), "user", u)
	ctx = tenant.SaveToContext(ctx, orgID)
	require.Error(t, RequireRole(ctx, model.RoleViewer), "unverified tenant switching must fail")
	ctx = Attach(context.Background(), u, &Workspace{ID: orgID, Role: model.RoleOperator})
	ctx = tenant.SaveToContext(ctx, otherUserID)
	require.Error(t, RequireRole(ctx, model.RoleViewer))
}

func TestWorkspaceListIsBoundedAndScopedToIdentityNotTenant(t *testing.T) {
	db := &workspaceDB{member: true, role: model.RoleViewer}
	u := &model.User{ID: userID, Role: model.RoleAdmin}
	ctx := Attach(context.Background(), u, &Workspace{ID: orgID, Role: model.RoleViewer})
	items, err := List(persistence.SaveToContext(ctx, db))
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, userID, items[0].ID)
	require.True(t, items[0].IsPersonal)
	db.member = false
	items, err = List(persistence.SaveToContext(ctx, db))
	require.NoError(t, err)
	require.Len(t, items, 1)
}

func TestRevalidateLongLivedMembershipAndRole(t *testing.T) {
	db := &workspaceDB{member: true, role: model.RoleOperator, userRole: model.RoleViewer}
	ctx := Attach(context.Background(), &model.User{ID: userID, Role: model.RoleAdmin}, &Workspace{ID: orgID, Role: model.RoleAdmin})
	fresh, err := Revalidate(ctx, transactioner{tx: db})
	require.NoError(t, err)
	u, err := CurrentUser(fresh)
	require.NoError(t, err)
	require.Equal(t, model.RoleViewer, u.Role)
	role, err := EffectiveRole(fresh)
	require.NoError(t, err)
	require.Equal(t, model.RoleOperator, role)
	db.member = false
	_, err = Revalidate(fresh, transactioner{tx: db})
	require.Equal(t, apperrors.Unauthorized, apperrors.ErrorCode(err))
	personal := Attach(context.Background(), u, &Workspace{ID: userID, Role: model.RoleAdmin, IsPersonal: true})
	fresh, err = Revalidate(personal, transactioner{tx: db})
	require.NoError(t, err)
	require.Error(t, RequireRole(fresh, model.RoleOperator))
}
