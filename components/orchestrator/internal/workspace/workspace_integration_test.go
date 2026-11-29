//go:build integration

package workspace_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/group"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// This opt-in test is ONLY for a disposable PostgreSQL instance. It creates and
// drops its own uniquely named schema, never uses public or existing app data.
func TestSharedWorkspacePostgres(t *testing.T) {
	dsn := os.Getenv("IOT_WORKSPACE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires an explicitly supplied disposable PostgreSQL database")
	}
	admin, err := sqlx.Connect("postgres", dsn)
	require.NoError(t, err)
	defer admin.Close()
	schema := "workspace_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(`CREATE SCHEMA ` + pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	defer func() {
		_, err := admin.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(schema) + ` CASCADE`)
		require.NoError(t, err)
	}()
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("options", "-csearch_path="+schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("postgres", u.String())
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(8)
	files, err := filepath.Glob("../../../database/migrations/*.up.sql")
	require.NoError(t, err)
	version := func(path string) int { n, _ := strconv.Atoi(strings.Split(filepath.Base(path), "_")[0]); return n }
	sort.Slice(files, func(i, j int) bool { return version(files[i]) < version(files[j]) })
	require.NotEmpty(t, files)
	legacyUser, legacyOrg, legacyModel, legacyDevice := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, file := range files {
		// Test this feature's baseline through 22, independent of later backlog.
		if version(file) > 22 {
			continue
		}
		if version(file) == 21 {
			// Existing organization membership must not migrate the owner's
			// pre-workspace personal resources into a shared organization.
			_, err = db.Exec(`INSERT INTO users(id,username,password,role) VALUES ($1,'legacy','synthetic','ADMIN')`, legacyUser)
			require.NoError(t, err)
			_, err = db.Exec(`INSERT INTO organizations(id,name,owner_user_id) VALUES ($1,'Legacy team',$2)`, legacyOrg, legacyUser)
			require.NoError(t, err)
			_, err = db.Exec(`INSERT INTO data_models(id,tenant_id,name,description,schema) VALUES ($1,$2,'Legacy model','','{}')`, legacyModel, legacyUser)
			require.NoError(t, err)
			_, err = db.Exec(`INSERT INTO devices(id,tenant_id,name,data_model_id) VALUES ($1,$2,'Legacy device',$3)`, legacyDevice, legacyUser, legacyModel)
			require.NoError(t, err)
		}
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, "migration %s", file)
	}

	alice, bob, team := uuid.NewString(), uuid.NewString(), uuid.NewString()
	_, err = db.Exec(`INSERT INTO users(id,username,password,role) VALUES ($1,'alice','synthetic','ADMIN'),($2,'bob','synthetic','VIEWER')`, alice, bob)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO organizations(id,name,owner_user_id) VALUES ($1,'Shared', $2)`, team, alice)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO organization_members(id,organization_id,user_id,role) VALUES
		($1,$2,$3,'VIEWER'),($4,$2,$5,'OPERATOR')`, uuid.NewString(), team, alice, uuid.NewString(), bob)
	require.NoError(t, err)
	var tenants int
	require.NoError(t, db.Get(&tenants, `SELECT count(*) FROM tenants`))
	require.Equal(t, 5, tenants, "backfill plus registration and organization triggers register tenants")
	var legacyStoredTenant string
	require.NoError(t, db.Get(&legacyStoredTenant, `SELECT tenant_id FROM devices WHERE id=$1`, legacyDevice))
	require.Equal(t, legacyUser, legacyStoredTenant, "migration never changes legacy personal resource ownership")
	var legacyTeamResources int
	require.NoError(t, db.Get(&legacyTeamResources, `SELECT count(*) FROM devices WHERE tenant_id=$1`, legacyOrg))
	require.Zero(t, legacyTeamResources)
	personalModel, personalDevice, teamModel, teamDevice := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	_, err = db.Exec(`INSERT INTO data_models(id,tenant_id,name,description,schema) VALUES
		($1,$2,'Personal model','','{}'),($3,$4,'Shared model','','{}')`, personalModel, alice, teamModel, team)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO devices(id,tenant_id,name,data_model_id) VALUES
		($1,$2,'Personal device',$3),($4,$5,'Shared device',$6)`, personalDevice, alice, personalModel, teamDevice, team, teamModel)
	require.NoError(t, err)
	var storedTenant string
	require.NoError(t, db.Get(&storedTenant, `SELECT tenant_id FROM devices WHERE id=$1`, personalDevice))
	require.Equal(t, alice, storedTenant, "personal data remains user-owned")
	userBob := &model.User{ID: bob, Username: "bob", Role: model.RoleViewer}
	userAlice := &model.User{ID: alice, Username: "alice", Role: model.RoleAdmin}
	svc := group.NewService(group.NewRepository())
	var root, child *group.Group
	withIntegrationTx(t, db, userBob, team, func(ctx context.Context) {
		root, err = svc.Create(ctx, group.Input{Name: "Building"})
		require.NoError(t, err)
		child, err = svc.Create(ctx, group.Input{Name: "Floor", ParentID: &root.ID})
		require.NoError(t, err)
		_, err = svc.SetDevices(ctx, child.ID, []string{teamDevice}, true)
		require.NoError(t, err)
		_, err = svc.SetDevices(ctx, child.ID, []string{personalDevice}, true)
		require.Error(t, err)
		_, err = svc.Update(ctx, root.ID, group.Input{Name: "Building", ParentID: &child.ID})
		require.Error(t, err, "hierarchy cycle prevented")
	})
	withIntegrationTx(t, db, userAlice, team, func(ctx context.Context) {
		items, err := svc.List(ctx, nil, nil)
		require.NoError(t, err)
		require.Len(t, items, 2, "VIEWER reads shared groups created by teammate")
		_, err = svc.Create(ctx, group.Input{Name: "Denied"})
		require.Error(t, err, "global ADMIN does not override team VIEWER")
	})
	var personalGroup *group.Group
	withIntegrationTx(t, db, userAlice, "", func(ctx context.Context) {
		personalGroup, err = svc.Create(ctx, group.Input{Name: "Personal"})
		require.NoError(t, err)
		items, err := svc.List(ctx, nil, nil)
		require.NoError(t, err)
		require.Len(t, items, 1, "personal groups are not merged into team")
	})
	_, err = db.Exec(`INSERT INTO device_group_devices(tenant_id,group_id,device_id) VALUES ($1,$2,$3)`, team, child.ID, personalDevice)
	require.Error(t, err, "database rejects cross-tenant device association")
	_, err = db.Exec(`UPDATE device_groups SET parent_id=$1 WHERE tenant_id=$2 AND id=$3`, personalGroup.ID, team, root.ID)
	require.Error(t, err, "database rejects cross-tenant parent")
	_, err = db.Exec(`DELETE FROM organizations WHERE id=$1`, team)
	require.Error(t, err, "nonempty workspace deletion must not cascade resources")
	require.NoError(t, db.Get(&storedTenant, `SELECT tenant_id FROM devices WHERE id=$1`, teamDevice))
	require.Equal(t, team, storedTenant)
	teamWidget := uuid.NewString()
	_, err = db.Exec(`INSERT INTO widgets(id,tenant_id,name) VALUES ($1,$2,'Shared widget')`, teamWidget, team)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO widget_executions(id,widget_id,tenant_id,status,trigger)
		VALUES ($1,$2,$3,'QUEUED','MANUAL')`, uuid.NewString(), teamWidget, team)
	require.NoError(t, err, "migration 20 execution ownership accepts organization tenants")
	// Downgrade refuses team data rather than deleting it or changing ownership.
	down, err := os.ReadFile("../../../database/migrations/21_shared_workspaces.down.sql")
	require.NoError(t, err)
	conn, err := db.Connx(context.Background())
	require.NoError(t, err)
	_, err = conn.ExecContext(context.Background(), string(down))
	require.Error(t, err, "unsafe downgrade must be refused")
	_, rollbackErr := conn.ExecContext(context.Background(), "ROLLBACK")
	require.NoError(t, rollbackErr)
	require.NoError(t, conn.Close())

	// Concurrent opposite parent updates must not jointly create a cycle.
	var a, b *group.Group
	withIntegrationTx(t, db, userBob, team, func(ctx context.Context) {
		a, err = svc.Create(ctx, group.Input{Name: "A"})
		require.NoError(t, err)
		b, err = svc.Create(ctx, group.Input{Name: "B"})
		require.NoError(t, err)
	})
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, pair := range [][2]*group.Group{{a, b}, {b, a}} {
		wg.Add(1)
		go func(pair [2]*group.Group) {
			defer wg.Done()
			tx, err := db.Beginx()
			if err != nil {
				results <- err
				return
			}
			defer tx.Rollback()
			ctx := persistence.SaveToContext(context.Background(), tx)
			w, err := workspace.Resolve(ctx, userBob, team)
			if err == nil {
				ctx = workspace.Attach(ctx, userBob, w)
				_, err = svc.Update(ctx, pair[0].ID, group.Input{Name: pair[0].Name, ParentID: &pair[1].ID})
			}
			if err == nil {
				err = tx.Commit()
			}
			results <- err
		}(pair)
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			require.Equal(t, apperrors.InvalidData, apperrors.ErrorCode(err), "losing edit is rejected as a hierarchy cycle, not a database deadlock")
		}
	}
	require.Equal(t, 1, successes, "tenant lock serializes hierarchy validation")
	_, err = db.Exec(`DELETE FROM organization_members WHERE organization_id=$1 AND user_id=$2`, team, bob)
	require.NoError(t, err)
	tx, err := db.Beginx()
	require.NoError(t, err)
	_, err = workspace.Resolve(persistence.SaveToContext(context.Background(), tx), userBob, team)
	require.Error(t, err, "removed member denied on next request")
	require.NoError(t, tx.Rollback())

	// Explicit cleanup (synthetic fixtures only) allows deletion without orphaning
	// the tenant registry; existing personal records remain intact.
	_, err = db.Exec(`DELETE FROM device_groups WHERE tenant_id=$1`, team)
	require.NoError(t, err)
	_, err = db.Exec(`DELETE FROM devices WHERE tenant_id=$1`, team)
	require.NoError(t, err)
	_, err = db.Exec(`DELETE FROM widgets WHERE tenant_id=$1`, team)
	require.NoError(t, err)
	_, err = db.Exec(`DELETE FROM data_models WHERE tenant_id=$1`, team)
	require.NoError(t, err)
	_, err = db.Exec(`DELETE FROM organizations WHERE id=$1`, team)
	require.NoError(t, err)
	var remaining int
	require.NoError(t, db.Get(&remaining, `SELECT count(*) FROM tenants WHERE id=$1`, team))
	require.Zero(t, remaining)
	require.NoError(t, db.Get(&storedTenant, `SELECT tenant_id FROM devices WHERE id=$1`, personalDevice))
	require.Equal(t, alice, storedTenant)
	for _, name := range []string{"22_device_groups.down.sql", "21_shared_workspaces.down.sql"} {
		data, err := os.ReadFile(filepath.Join("../../../database/migrations", name))
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, "downgrade %s", name)
	}
	require.NoError(t, db.Get(&storedTenant, `SELECT tenant_id FROM devices WHERE id=$1`, personalDevice))
	require.Equal(t, alice, storedTenant)
}

func withIntegrationTx(t *testing.T, db *sqlx.DB, u *model.User, id string, fn func(context.Context)) {
	t.Helper()
	tx, err := db.Beginx()
	require.NoError(t, err)
	defer tx.Rollback()
	ctx := persistence.SaveToContext(context.Background(), tx)
	w, err := workspace.Resolve(ctx, u, id)
	require.NoError(t, err, fmt.Sprintf("select workspace %s", id))
	fn(workspace.Attach(ctx, u, w))
	require.NoError(t, tx.Commit())
}
