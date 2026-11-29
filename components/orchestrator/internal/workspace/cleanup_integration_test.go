//go:build integration

package workspace_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/metric"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func cleanupFixture(t *testing.T) (*sqlx.Tx, string, string) {
	t.Helper()
	dsn := os.Getenv("APP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable database test script")
	}
	db, err := sqlx.Connect("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	tx, err := db.Beginx()
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	owner, org := uuid.NewString(), uuid.NewString()
	_, err = tx.Exec(`INSERT INTO users(id,username,password,role) VALUES($1,$2,'synthetic','ADMIN')`, owner, "cleanup-"+owner)
	require.NoError(t, err)
	_, err = tx.Exec(`INSERT INTO organizations(id,name,owner_user_id) VALUES($1,'Cleanup fixture',$2)`, org, owner)
	require.NoError(t, err)
	return tx, owner, org
}

func TestWorkspaceDeletionAllowsExpiredDiscoveries(t *testing.T) {
	tx, owner, org := cleanupFixture(t)
	_, err := tx.Exec(`INSERT INTO discovered_devices(id,tenant_id,fingerprint,name,protocol,address,service_type,last_seen_at,expires_at)
	VALUES($1,$2,'expired','Expired','SSDP','192.0.2.1','synthetic',now()-interval '2 hours',now()-interval '1 hour')`, uuid.NewString(), org)
	require.NoError(t, err)
	var count int
	require.NoError(t, tx.Get(&count, `SELECT count(*) FROM discovered_devices WHERE tenant_id=$1 AND expires_at>now()`, org))
	require.Zero(t, count)
	_, err = tx.Exec(`DELETE FROM organizations WHERE id=$1`, org)
	require.NoError(t, err)
	require.NoError(t, tx.Get(&count, `SELECT count(*) FROM discovered_devices WHERE tenant_id=$1`, org))
	require.Zero(t, count, "expired residue must cascade away")
	require.NoError(t, tx.Get(&count, `SELECT count(*) FROM tenants WHERE id=$1`, owner))
	require.Equal(t, 1, count, "personal tenant must remain untouched")
}

func TestWorkspaceDeletionStillRejectsActiveDiscoveries(t *testing.T) {
	tx, _, org := cleanupFixture(t)
	_, err := tx.Exec(`INSERT INTO discovered_devices(id,tenant_id,fingerprint,name,protocol,address,service_type,last_seen_at,expires_at)
	VALUES($1,$2,'active','Active','SSDP','192.0.2.1','synthetic',now(),now()+interval '1 hour')`, uuid.NewString(), org)
	require.NoError(t, err)
	_, err = tx.Exec(`DELETE FROM organizations WHERE id=$1`, org)
	require.Error(t, err, "active candidates must still require explicit removal")
}

func TestWorkspaceDeletionCleansOnlyItsOrphanedRollups(t *testing.T) {
	tx, owner, org := cleanupFixture(t)
	modelID, deviceID := uuid.NewString(), uuid.NewString()
	_, err := tx.Exec(`INSERT INTO data_models(id,tenant_id,name,description,schema) VALUES($1,$2,'Model','','{}')`, modelID, org)
	require.NoError(t, err)
	_, err = tx.Exec(`INSERT INTO devices(id,tenant_id,name,data_model_id) VALUES($1,$2,'Device',$3)`, deviceID, org, modelID)
	require.NoError(t, err)
	_, err = tx.Exec(`INSERT INTO device_metrics(id,device_id,tenant_id,metric_name,metric_value,recorded_at,created_at) VALUES($1,$2,$3,'temperature',25,now(),now())`, uuid.NewString(), deviceID, org)
	require.NoError(t, err)
	ctx := persistence.SaveToContext(context.Background(), &persistence.Transaction{Tx: tx})
	_, err = metric.NewRepository(metric.NewConverter()).RollupHourly(ctx, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	_, err = tx.Exec(`INSERT INTO device_metrics_hourly(device_id,tenant_id,metric_name,bucket,sum_value,count_value,min_value,max_value,avg_value)
	VALUES($1,$2,'other',date_trunc('hour',now()),1,1,1,1,1)`, uuid.NewString(), owner)
	require.NoError(t, err)
	_, err = tx.Exec(`DELETE FROM devices WHERE id=$1`, deviceID)
	require.NoError(t, err)
	_, err = tx.Exec(`DELETE FROM data_models WHERE id=$1`, modelID)
	require.NoError(t, err)
	var count int
	require.NoError(t, tx.Get(&count, `SELECT count(*) FROM device_metrics_hourly WHERE tenant_id=$1`, org))
	require.Equal(t, 1, count, "fixture must retain historical rollup after device deletion")
	_, err = tx.Exec(`DELETE FROM organizations WHERE id=$1`, org)
	require.NoError(t, err)
	require.NoError(t, tx.Get(&count, `SELECT count(*) FROM device_metrics_hourly WHERE tenant_id=$1`, org))
	require.Zero(t, count)
	require.NoError(t, tx.Get(&count, `SELECT count(*) FROM device_metrics_hourly WHERE tenant_id=$1`, owner))
	require.Equal(t, 1, count, "another workspace's history must not be purged")
}
