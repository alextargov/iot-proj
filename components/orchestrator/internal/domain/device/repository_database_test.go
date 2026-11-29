package device

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

// Consume only the explicitly disposable database supplied by the test harness.
// Every synthetic row and write stays in an outer transaction that rolls back.
func TestSimulatedOperationCredentialChangesDatabase(t *testing.T) {
	dsn := os.Getenv("APP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable database test script")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := sqlx.ConnectContext(ctx, "postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()

	owner, foreignOwner, dataModel, deviceID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	_, err = tx.ExecContext(ctx, `INSERT INTO users(id,username,password,role) VALUES
		($1,$2,'synthetic','ADMIN'),($3,$4,'synthetic','ADMIN')`, owner, "status-test-"+owner, foreignOwner, "status-test-"+foreignOwner)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO data_models(id,tenant_id,name,description,schema) VALUES ($1,$2,'Status fixture','','{}')`, dataModel, owner)
	require.NoError(t, err)
	oldTime := time.Now().Add(-time.Hour).Truncate(time.Second)
	_, err = tx.ExecContext(ctx, `INSERT INTO devices(id,tenant_id,name,status,data_model_id,tags,communication_token,client_cert,client_cert_key,client_cert_serial,client_cert_expires_at,updated_at)
		VALUES ($1,$2,'Original fixture','UNREACHABLE',$3,'[]','synthetic-old-token','synthetic-cert','synthetic-key','synthetic-serial',$4,$4)`, deviceID, owner, dataModel, oldTime)
	require.NoError(t, err)

	base := persistence.SaveToContext(ctx, tx)
	selected := tenant.SaveToContext(base, owner)
	r := NewRepository(NewConverter(nil, nil))
	s := NewService(r, nil, nil, nil)
	s.SetOperationHandler(operationHandlerFunc(func(ctx context.Context, id string, _ model.OperationType) (bool, error) {
		// Run the competing writer after SendOperation fetched its old snapshot.
		auth, err := json.Marshal(model.Auth{CredentialForDevice: model.CredentialData{BearerToken: &model.TokenCredentialData{Token: "synthetic-new-bearer"}}})
		if err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE devices SET communication_token='synthetic-new-token',client_cert=NULL,client_cert_key=NULL,client_cert_serial=NULL,client_cert_expires_at=NULL,
			name='Changed fixture',auth=$1 WHERE id=$2`, string(auth), id)
		return true, err
	}))
	require.NoError(t, s.SendOperation(selected, deviceID, model.OperationTypeTurnOn))
	stored, err := r.Get(selected, deviceID, owner)
	require.NoError(t, err)
	require.Equal(t, "synthetic-new-token", *stored.CommunicationToken)
	require.Nil(t, stored.ClientCert)
	require.Nil(t, stored.ClientCertKey)
	require.Nil(t, stored.ClientCertSerial)
	require.Nil(t, stored.ClientCertExpiresAt)
	require.Equal(t, "synthetic-new-bearer", stored.Auth.CredentialForDevice.BearerToken.Token)
	require.Equal(t, "Changed fixture", stored.Name)
	require.Equal(t, model.DeviceStatusACTIVE, stored.Status)
	require.True(t, stored.UpdatedAt.After(oldTime))

	require.Error(t, r.UpdateStatus(tenant.SaveToContext(base, foreignOwner), deviceID, model.DeviceStatusError))
	unchanged, err := r.Get(selected, deviceID, owner)
	require.NoError(t, err)
	require.Equal(t, model.DeviceStatusACTIVE, unchanged.Status, "foreign caller must not update operational status")
	require.Equal(t, *stored.UpdatedAt, *unchanged.UpdatedAt)

	require.NoError(t, tx.Rollback())
	var leftovers int
	require.NoError(t, db.GetContext(ctx, &leftovers, `SELECT count(*) FROM users WHERE id IN ($1,$2)`, owner, foreignOwner))
	require.Zero(t, leftovers)
}
