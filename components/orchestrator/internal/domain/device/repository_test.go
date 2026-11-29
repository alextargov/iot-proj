package device

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/stretchr/testify/require"
)

type statusResult int64

func (r statusResult) LastInsertId() (int64, error) { return 0, nil }
func (r statusResult) RowsAffected() (int64, error) { return int64(r), nil }

type statusPersistence struct {
	persistence.PersistenceOp
	query string
	args  []any
	rows  int64
	err   error
}

func (p *statusPersistence) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	p.query, p.args = query, args
	return statusResult(p.rows), p.err
}

func TestRepositoryUpdateStatusUsesOnlyStatusTimestampAndCallerTenant(t *testing.T) {
	p := &statusPersistence{rows: 1}
	ctx := tenant.SaveToContext(persistence.SaveToContext(context.Background(), p), statusTestTenant)
	r := NewRepository(nil)
	before := time.Now()
	require.NoError(t, r.UpdateStatus(ctx, statusTestDevice, model.DeviceStatusACTIVE))
	require.Equal(t, "UPDATE public.devices SET status = $1, updated_at = $2 WHERE id = $3 AND tenant_id = $4", p.query)
	require.Len(t, p.args, 4)
	require.Equal(t, "ACTIVE", p.args[0])
	updatedAt, ok := p.args[1].(*time.Time)
	require.True(t, ok)
	require.False(t, updatedAt.Before(before))
	require.False(t, updatedAt.After(time.Now()))
	require.Equal(t, statusTestDevice, p.args[2])
	require.Equal(t, statusTestTenant, p.args[3])
}

func TestRepositoryUpdateStatusRequiresTenant(t *testing.T) {
	for _, ctx := range []context.Context{context.Background(), tenant.SaveToContext(context.Background(), "")} {
		p := &statusPersistence{rows: 1}
		ctx = persistence.SaveToContext(ctx, p)
		require.Error(t, NewRepository(nil).UpdateStatus(ctx, statusTestDevice, model.DeviceStatusACTIVE))
		require.Empty(t, p.query, "missing caller scope must not issue an update")
	}
}

func TestRepositoryUpdateStatusRejectsUnmatchedTenantOrDevice(t *testing.T) {
	p := &statusPersistence{rows: 0}
	ctx := tenant.SaveToContext(persistence.SaveToContext(context.Background(), p), statusTestTenant)
	require.Error(t, NewRepository(nil).UpdateStatus(ctx, statusTestDevice, model.DeviceStatusACTIVE))
}

func TestRepositoryUpdateStatusReturnsPersistenceError(t *testing.T) {
	failure := errors.New("synthetic persistence failure")
	p := &statusPersistence{err: failure}
	ctx := tenant.SaveToContext(persistence.SaveToContext(context.Background(), p), statusTestTenant)
	require.Error(t, NewRepository(nil).UpdateStatus(ctx, statusTestDevice, model.DeviceStatusACTIVE))
	require.NotEmpty(t, p.query)
}
