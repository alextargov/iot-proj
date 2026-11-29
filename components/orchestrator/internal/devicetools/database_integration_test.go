//go:build integration

package devicetools

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/device"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/host"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/metric"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/pubsub"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	internaluuid "github.com/alextargov/iot-proj/components/orchestrator/internal/uuid"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// This test consumes ONLY the explicitly disposable database supplied by
// scripts/test-backlog-database.sh. All fixtures, including worker writes, live
// in one outer transaction that is always rolled back. Worker Begin/Commit calls
// execute real PostgreSQL savepoints inside that transaction; they never commit
// synthetic users/workspaces/devices into public or obstruct migration rollback.
// It does not start the asynchronous worker or perform any LAN/HTTP requests.
func TestDeviceToolsPostgres(t *testing.T) {
	dsn := os.Getenv("APP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires APP_TEST_DATABASE_URL from the disposable database test script")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db, err := sqlx.ConnectContext(ctx, "postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	// Register immediately so a fixture/setup failure cannot leak rows or locks.
	t.Cleanup(func() { _ = tx.Rollback() })
	_, err = tx.ExecContext(ctx, `SET LOCAL statement_timeout = '5s'`)
	require.NoError(t, err)

	alice, bob, team := uuid.NewString(), uuid.NewString(), uuid.NewString()
	personalModel, sharedModel := uuid.NewString(), uuid.NewString()
	personalDevice, sharedDevice := uuid.NewString(), uuid.NewString()
	_, err = tx.ExecContext(ctx, `INSERT INTO users(id,username,password,role) VALUES
		($1,$2,'synthetic-test-password','ADMIN'),($3,$4,'synthetic-test-password','VIEWER')`,
		alice, "tools-alice-"+alice, bob, "tools-bob-"+bob)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO organizations(id,name,owner_user_id) VALUES ($1,'Device tools fixture',$2)`, team, alice)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO organization_members(id,organization_id,user_id,role) VALUES
		($1,$2,$3,'VIEWER'),($4,$2,$5,'OPERATOR')`, uuid.NewString(), team, alice, uuid.NewString(), bob)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO data_models(id,tenant_id,name,description,schema) VALUES
		($1,$2,'Personal fixture model','','{}'),($3,$4,'Shared fixture model','','{}')`, personalModel, alice, sharedModel, team)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO devices(id,tenant_id,name,data_model_id,status,tags,created_at,updated_at) VALUES
		($1,$2,'Personal fixture device',$3,'INITIAL','[]',now(),now()),
		($4,$5,'Shared fixture device',$6,'INITIAL','[]',now(),now())`, personalDevice, alice, personalModel, sharedDevice, team, sharedModel)
	require.NoError(t, err)

	base := persistence.SaveToContext(ctx, tx)
	aliceUser := &model.User{ID: alice, Username: "tools-alice-" + alice, Role: model.RoleAdmin}
	bobUser := &model.User{ID: bob, Username: "tools-bob-" + bob, Role: model.RoleViewer}
	selected := func(u *model.User, id string) context.Context {
		w, err := workspace.Resolve(base, u, id)
		require.NoError(t, err)
		return workspace.Attach(base, u, w)
	}
	personalCtx, sharedCtx, viewerCtx := selected(aliceUser, alice), selected(bobUser, team), selected(aliceUser, team)
	require.NoError(t, Authorize(sharedCtx, true), "workspace OPERATOR need not be a global OPERATOR")
	require.NoError(t, Authorize(viewerCtx, false))
	require.Error(t, Authorize(viewerCtx, true), "global ADMIN must not override workspace VIEWER")
	require.Error(t, Authorize(tenant.SaveToContext(sharedCtx, alice), false), "unverified tenant replacement fails closed")

	transactions := &toolsFixtureTransactions{db: db, tx: tx, ctx: ctx}
	uuids := internaluuid.NewService()
	hardware := &toolsHardwareGuard{}
	devices := device.NewService(device.NewRepository(device.NewConverter(host.NewConverter(), auth.NewConverter())), uuids, hardware, nil)
	metrics := metric.NewService(metric.NewRepository(metric.NewConverter()), uuids)
	alerts, rules := &toolsSQLObserver{t: t}, &toolsSQLObserver{t: t}
	metrics.SetAlertEvaluator(alerts)
	metrics.SetRuleEvaluator(rules)
	bus := pubsub.NewMetricPubSub(logrus.New())
	metrics.SetMetricPublisher(bus)
	repo := NewRepository()
	tools := NewService(transactions, repo, devices, metrics)
	now := time.Now().UTC().Truncate(time.Second)
	tools.now = func() time.Time { return now }
	devices.SetOperationHandler(tools)
	inputFor := func(id string) SimulatorInput {
		unit := "°C"
		return SimulatorInput{DeviceID: id, Name: "SQL simulator", MetricName: "temperature", Unit: &unit,
			Pattern: "STEP", MinValue: 10, MaxValue: 30, IntervalSeconds: 1, PeriodSeconds: 4, SimulateOperations: true}
	}
	stored := func(t *testing.T, id, tnt string) *Simulator {
		t.Helper()
		item, err := repo.GetSimulator(base, tnt, id)
		require.NoError(t, err)
		return item
	}
	metricCount := func(t *testing.T, id string) int {
		t.Helper()
		var count int
		require.NoError(t, tx.GetContext(ctx, &count, `SELECT count(*) FROM device_metrics WHERE device_id=$1`, id))
		return count
	}

	t.Run("savepoint fixture callbacks flush only on logical commit", func(t *testing.T) {
		inner, err := transactions.Begin()
		require.NoError(t, err)
		workCtx := persistence.SaveToContext(ctx, inner)
		var called []string
		register := func(name string) {
			require.NoError(t, persistence.AfterCommit(workCtx, func(context.Context) { called = append(called, name) }))
		}
		register("outer")
		_, err = inner.ExecContext(workCtx, "SAVEPOINT simulator_metric")
		require.NoError(t, err)
		register("discarded")
		_, err = inner.ExecContext(workCtx, "ROLLBACK TO SAVEPOINT simulator_metric")
		require.NoError(t, err)
		register("retry")
		_, err = inner.ExecContext(workCtx, "RELEASE SAVEPOINT simulator_metric")
		require.NoError(t, err)
		require.Empty(t, called)
		require.NoError(t, inner.Commit())
		require.Equal(t, []string{"outer", "retry"}, called)
		inner, err = transactions.Begin()
		require.NoError(t, err)
		workCtx = persistence.SaveToContext(ctx, inner)
		register("rolled back")
		require.NoError(t, inner.Rollback())
		require.Equal(t, []string{"outer", "retry"}, called)
	})

	t.Run("persisted lifecycle worker restart and hardware-free operations", func(t *testing.T) {
		var simulator *Simulator
		err := tools.InTransaction(sharedCtx, func(workCtx context.Context) error {
			var createErr error
			simulator, createErr = tools.CreateSimulator(workCtx, inputFor(sharedDevice))
			return createErr
		})
		require.NoError(t, err)
		item := stored(t, simulator.ID, team)
		require.Equal(t, Stopped, item.State)
		require.Nil(t, item.NextRunAt)
		require.Equal(t, "°C", *item.Unit)
		input := inputFor(sharedDevice)
		input.Name, input.Unit, input.MetricName = "Updated SQL simulator", nil, "sql-temperature"
		_, err = tools.UpdateSimulator(sharedCtx, item.ID, input)
		require.NoError(t, err)
		item = stored(t, item.ID, team)
		require.Equal(t, input.Name, item.Name)
		require.Equal(t, input.MetricName, item.MetricName)
		require.Nil(t, item.Unit, "nullable input persists as SQL NULL")
		_, err = tools.SetSimulatorState(sharedCtx, item.ID, Running)
		require.NoError(t, err)
		ch := bus.Subscribe(sharedDevice)
		defer bus.Unsubscribe(sharedDevice, ch)
		before := metricCount(t, sharedDevice)
		require.NoError(t, tools.RunOnce(ctx, now))
		item = stored(t, item.ID, team)
		require.Equal(t, 1, item.SampleCount)
		require.True(t, now.Equal(*item.LastRunAt))
		require.True(t, now.Add(time.Second).Equal(*item.NextRunAt))
		require.Nil(t, item.LastError)
		require.Equal(t, before+1, metricCount(t, sharedDevice))
		select {
		case event := <-ch:
			require.Equal(t, team, event.TenantID)
			require.Equal(t, sharedDevice, event.DeviceID)
			require.Equal(t, "sql-temperature", event.MetricName)
			require.Equal(t, 10.0, event.MetricValue)
			var value float64
			require.NoError(t, tx.GetContext(ctx, &value, `SELECT metric_value FROM device_metrics WHERE id=$1 AND tenant_id=$2`, event.ID, team))
			require.Equal(t, event.MetricValue, value, "published metric is the persisted shared-service record")
		default:
			t.Fatal("shared metric recorder did not publish the persisted sample")
		}
		require.Len(t, alerts.items, 1)
		require.Len(t, rules.items, 1)
		require.NoError(t, tools.RunOnce(ctx, now))
		require.Equal(t, before+1, metricCount(t, sharedDevice), "not-yet-due config emits nothing")

		// No in-memory state is transferred: a new service resumes from actual SQL.
		restarted := NewService(transactions, NewRepository(), devices, metrics)
		restarted.now = func() time.Time { return now }
		devices.SetOperationHandler(restarted)
		now = now.Add(time.Hour)
		require.NoError(t, restarted.RunOnce(ctx, now))
		item = stored(t, item.ID, team)
		require.Equal(t, 2, item.SampleCount)
		require.Equal(t, before+2, metricCount(t, sharedDevice), "restart emits one due sample, not a downtime backlog")
		require.True(t, now.Add(time.Second).Equal(*item.NextRunAt))

		// The real device service routes through the operation handler. The host
		// boundary would fail immediately if called; HTTP cannot be attempted.
		require.NoError(t, devices.SendOperation(sharedCtx, sharedDevice, model.OperationTypeTurnOff))
		require.Zero(t, hardware.lookups)
		item = stored(t, item.ID, team)
		require.Equal(t, Paused, item.State)
		require.Equal(t, 2, item.SampleCount)
		require.Nil(t, item.NextRunAt)
		var deviceStatus string
		require.NoError(t, tx.GetContext(ctx, &deviceStatus, `SELECT status FROM devices WHERE id=$1`, sharedDevice))
		require.Equal(t, string(model.DeviceStatusACTIVE), deviceStatus)
		now = now.Add(time.Hour)
		require.NoError(t, restarted.RunOnce(ctx, now))
		require.Equal(t, before+2, metricCount(t, sharedDevice), "PAUSED state survives a new worker pass")
		require.NoError(t, devices.SendOperation(sharedCtx, sharedDevice, model.OperationTypeTurnOn))
		require.Zero(t, hardware.lookups)
		require.NoError(t, restarted.RunOnce(ctx, now))
		require.Equal(t, 3, stored(t, item.ID, team).SampleCount)
		var latest float64
		require.NoError(t, tx.GetContext(ctx, &latest, `SELECT metric_value FROM device_metrics WHERE device_id=$1 ORDER BY recorded_at DESC LIMIT 1`, sharedDevice))
		require.Equal(t, 30.0, latest, "resumption retains STEP phase")

		// Real FinishSample SQL must not undo an operation emitted by a rule in
		// this same transaction while evaluating the freshly persisted metric.
		rules.afterRecord = func(ruleCtx context.Context) error {
			return devices.SendOperation(ruleCtx, sharedDevice, model.OperationTypeTurnOff)
		}
		now = now.Add(time.Second)
		require.NoError(t, restarted.RunOnce(ctx, now))
		item = stored(t, item.ID, team)
		require.Equal(t, Paused, item.State)
		require.Nil(t, item.NextRunAt)
		require.Equal(t, 4, item.SampleCount)
		rules.afterRecord = nil
		_, err = restarted.SetSimulatorState(sharedCtx, item.ID, Stopped)
		require.NoError(t, err)
		item = stored(t, item.ID, team)
		require.Zero(t, item.SampleCount)
		require.Nil(t, item.LastRunAt)
		input.SimulateOperations = false
		_, err = restarted.UpdateSimulator(sharedCtx, item.ID, input)
		require.NoError(t, err)
		require.ErrorContains(t, devices.SendOperation(sharedCtx, sharedDevice, model.OperationTypeTurnOn), "hardware lookup blocked by test")
		require.Equal(t, 1, hardware.lookups, "opt-out reaches only the guarded host boundary, never HTTP")
		require.NoError(t, restarted.DeleteSimulator(sharedCtx, item.ID))
		_, err = repo.GetSimulator(base, team, item.ID)
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("cross-tenant service and repository rejection", func(t *testing.T) {
		personal, err := tools.CreateSimulator(personalCtx, inputFor(personalDevice))
		require.NoError(t, err)
		shared, err := tools.CreateSimulator(sharedCtx, inputFor(sharedDevice))
		require.NoError(t, err)
		items, err := tools.ListSimulators(sharedCtx)
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, shared.ID, items[0].ID)
		_, err = tools.CreateSimulator(sharedCtx, inputFor(personalDevice))
		require.ErrorIs(t, err, ErrNotFound)
		_, err = tools.UpdateSimulator(sharedCtx, personal.ID, inputFor(sharedDevice))
		require.ErrorIs(t, err, ErrNotFound)
		_, err = tools.UpdateSimulator(sharedCtx, shared.ID, inputFor(personalDevice))
		require.ErrorIs(t, err, ErrNotFound)
		_, err = tools.SetSimulatorState(sharedCtx, personal.ID, Running)
		require.ErrorIs(t, err, ErrNotFound)
		require.ErrorIs(t, tools.DeleteSimulator(sharedCtx, personal.ID), ErrNotFound)
		_, err = repo.GetSimulator(base, team, personal.ID)
		require.ErrorIs(t, err, ErrNotFound)
		forged := *personal
		forged.ID, forged.TenantID = uuid.NewString(), team
		require.ErrorIs(t, repo.SaveSimulator(base, &forged, true), ErrNotFound, "INSERT SELECT SQL rejects foreign-device associations without relying on the service")
		forged = *shared
		forged.DeviceID = personalDevice
		require.ErrorIs(t, repo.SaveSimulator(base, &forged, false), ErrNotFound, "UPDATE SQL rejects moving a simulator to a foreign device")
		handled, err := tools.HandleDeviceOperation(sharedCtx, personalDevice, model.OperationTypeTurnOn)
		require.ErrorIs(t, err, ErrNotFound)
		require.False(t, handled)
		require.Error(t, devices.SendOperation(sharedCtx, personalDevice, model.OperationTypeTurnOn))
		require.NoError(t, tools.DeleteSimulator(personalCtx, personal.ID))
		require.NoError(t, tools.DeleteSimulator(sharedCtx, shared.ID))
	})

	t.Run("discovery upsert expiry and workspace isolation", func(t *testing.T) {
		location, server := "http://192.168.1.20:8080/device.xml", "Synthetic SSDP test"
		candidate := DiscoveryInput{Fingerprint: strings.Repeat("a", 64), Name: "LAN fixture", Protocol: "SSDP", Address: "192.168.1.20",
			ServiceType: "upnp:rootdevice", Location: &location, Server: &server, TTLSeconds: 30}
		var initial []*Discovery
		err := tools.InTransaction(sharedCtx, func(workCtx context.Context) error {
			var reportErr error
			initial, reportErr = tools.ReportDiscoveries(workCtx, []DiscoveryInput{candidate, candidate})
			return reportErr
		})
		require.NoError(t, err)
		require.Len(t, initial, 1)
		sharedID := initial[0].ID
		require.Equal(t, team, initial[0].TenantID)
		require.Equal(t, server, *initial[0].Server)
		require.True(t, now.Add(30*time.Second).Equal(initial[0].ExpiresAt))
		now = now.Add(time.Second)
		candidate.Name, candidate.Server, candidate.Location, candidate.TTLSeconds = "Refreshed fixture", nil, nil, 60
		refreshed, err := tools.ReportDiscoveries(sharedCtx, []DiscoveryInput{candidate})
		require.NoError(t, err)
		require.Equal(t, sharedID, refreshed[0].ID, "real scoped ON CONFLICT preserves candidate identity")
		require.Equal(t, candidate.Name, refreshed[0].Name)
		require.Nil(t, refreshed[0].Server)
		require.Nil(t, refreshed[0].Location)
		require.True(t, now.Equal(refreshed[0].LastSeenAt))
		personal, err := tools.ReportDiscoveries(personalCtx, []DiscoveryInput{candidate})
		require.NoError(t, err)
		require.NotEqual(t, sharedID, personal[0].ID, "same fingerprint in another workspace creates a separate candidate")
		sharedItems, err := tools.ListDiscoveries(sharedCtx)
		require.NoError(t, err)
		require.Len(t, sharedItems, 1)
		require.Equal(t, sharedID, sharedItems[0].ID)
		require.ErrorIs(t, tools.DeleteDiscovery(personalCtx, sharedID), ErrNotFound)
		require.ErrorIs(t, tools.DeleteDiscovery(sharedCtx, personal[0].ID), ErrNotFound)
		var devicesCount int
		require.NoError(t, tx.GetContext(ctx, &devicesCount, `SELECT count(*) FROM devices WHERE tenant_id IN ($1,$2)`, alice, team))
		require.Equal(t, 2, devicesCount, "reporting candidates never creates device rows")
		now = refreshed[0].ExpiresAt
		sharedItems, err = tools.ListDiscoveries(sharedCtx)
		require.NoError(t, err)
		require.Empty(t, sharedItems, "TTL excludes a candidate at its exact expiry")
		candidate.Fingerprint = strings.Repeat("b", 64)
		_, err = tools.ReportDiscoveries(sharedCtx, []DiscoveryInput{candidate})
		require.NoError(t, err)
		var expiredShared, expiredPersonal int
		require.NoError(t, tx.GetContext(ctx, &expiredShared, `SELECT count(*) FROM discovered_devices WHERE id=$1`, sharedID))
		require.NoError(t, tx.GetContext(ctx, &expiredPersonal, `SELECT count(*) FROM discovered_devices WHERE id=$1`, personal[0].ID))
		require.Zero(t, expiredShared, "submission prunes this workspace's expired SQL rows")
		require.Equal(t, 1, expiredPersonal, "pruning must not modify another workspace")
		require.NoError(t, tools.DeleteDiscovery(personalCtx, personal[0].ID))
		sharedItems, err = tools.ListDiscoveries(sharedCtx)
		require.NoError(t, err)
		require.Len(t, sharedItems, 1)
		require.NoError(t, tools.DeleteDiscovery(sharedCtx, sharedItems[0].ID))
	})

	t.Run("SQL recording failure recovers through worker savepoint", func(t *testing.T) {
		failing := NewService(transactions, NewRepository(), devices, toolsRejectedMetric{recorder: metrics})
		failing.now = func() time.Time { return now }
		item, err := failing.CreateSimulator(sharedCtx, inputFor(sharedDevice))
		require.NoError(t, err)
		_, err = failing.SetSimulatorState(sharedCtx, item.ID, Running)
		require.NoError(t, err)
		before := metricCount(t, sharedDevice)
		alertCount, ruleCount := len(alerts.items), len(rules.items)
		require.NoError(t, failing.RunOnce(ctx, now), "failed INSERT must not leave the transaction aborted")
		item = stored(t, item.ID, team)
		require.Zero(t, item.SampleCount)
		require.Nil(t, item.LastRunAt)
		require.NotNil(t, item.LastError)
		require.True(t, now.Add(time.Second).Equal(*item.NextRunAt))
		require.Equal(t, before, metricCount(t, sharedDevice))
		require.Len(t, alerts.items, alertCount)
		require.Len(t, rules.items, ruleCount)
		failing.metrics = metrics
		now = *item.NextRunAt
		require.NoError(t, failing.RunOnce(ctx, now))
		item = stored(t, item.ID, team)
		require.Equal(t, 1, item.SampleCount)
		require.Nil(t, item.LastError)
		require.Equal(t, before+1, metricCount(t, sharedDevice))
		require.NoError(t, failing.DeleteSimulator(sharedCtx, item.ID))
	})

	require.NoError(t, tx.Rollback())
	var leftovers int
	require.NoError(t, db.GetContext(ctx, &leftovers, `SELECT count(*) FROM users WHERE id IN ($1,$2)`, alice, bob))
	require.Zero(t, leftovers, "the outer fixture rollback removes every synthetic owner and all worker writes")
}

// This is a test-only transaction adapter, not a fake database. Every repository
// operation and worker SAVEPOINT/ROLLBACK/RELEASE runs on the actual sqlx.Tx.
type toolsFixtureTransactions struct {
	db  *sqlx.DB
	tx  *sqlx.Tx
	ctx context.Context
	seq int
}

func (f *toolsFixtureTransactions) Begin() (persistence.PersistenceTx, error) {
	f.seq++
	name := fmt.Sprintf("tools_fixture_%d", f.seq)
	if _, err := f.tx.ExecContext(f.ctx, "SAVEPOINT "+name); err != nil {
		return nil, err
	}
	return &toolsFixtureTx{Tx: f.tx, ctx: f.ctx, name: name}, nil
}

func (f *toolsFixtureTransactions) RollbackUnlessCommitted(_ context.Context, tx persistence.PersistenceTx) bool {
	inner := tx.(*toolsFixtureTx)
	if inner.closed {
		return false
	}
	_ = inner.Rollback()
	return true
}

func (f *toolsFixtureTransactions) PingContext(ctx context.Context) error {
	return f.db.PingContext(ctx)
}
func (f *toolsFixtureTransactions) Stats() sql.DBStats { return f.db.Stats() }

type toolsFixtureTx struct {
	*sqlx.Tx
	testCommitHooks
	ctx  context.Context
	name string
}

func (t *toolsFixtureTx) Commit() error {
	if t.closed {
		return sql.ErrTxDone
	}
	_, err := t.Tx.ExecContext(t.ctx, "RELEASE SAVEPOINT "+t.name)
	if err == nil {
		// This fixture's outer transaction is cleanup-only. Releasing the
		// worker's named savepoint models its successful production commit.
		t.flush()
	} else {
		t.discard()
	}
	return err
}

func (t *toolsFixtureTx) Rollback() error {
	if t.closed {
		return sql.ErrTxDone
	}
	t.discard()
	if _, err := t.Tx.ExecContext(t.ctx, "ROLLBACK TO SAVEPOINT "+t.name); err != nil {
		return err
	}
	_, err := t.Tx.ExecContext(t.ctx, "RELEASE SAVEPOINT "+t.name)
	return err
}

func (t *toolsFixtureTx) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	result, err := t.Tx.ExecContext(ctx, query, args...)
	if err == nil {
		t.track(query)
	}
	return result, err
}

type toolsHardwareGuard struct {
	device.HostService
	lookups int
}

func (h *toolsHardwareGuard) GetByDeviceID(context.Context, string) (*model.Host, error) {
	h.lookups++
	return nil, fmt.Errorf("hardware lookup blocked by test")
}

type toolsSQLObserver struct {
	t           *testing.T
	items       []model.DeviceMetric
	afterRecord func(context.Context) error
}

func (o *toolsSQLObserver) EvaluateMetric(ctx context.Context, item model.DeviceMetric) error {
	tnt, err := tenant.LoadFromContext(ctx)
	require.NoError(o.t, err)
	require.Equal(o.t, item.TenantID, tnt)
	op, err := persistence.FromCtx(ctx)
	require.NoError(o.t, err)
	var count int
	require.NoError(o.t, op.GetContext(ctx, &count, `SELECT count(*) FROM device_metrics WHERE id=$1 AND tenant_id=$2 AND device_id=$3`, item.ID, tnt, item.DeviceID))
	require.Equal(o.t, 1, count, "evaluation receives the tenant context and active transaction containing the persisted sample")
	o.items = append(o.items, item)
	if o.afterRecord != nil {
		return o.afterRecord(ctx)
	}
	return nil
}

type toolsRejectedMetric struct{ recorder MetricRecorder }

func (r toolsRejectedMetric) RecordMetric(ctx context.Context, input model.DeviceMetricInput) (*model.DeviceMetric, error) {
	// Actual varchar(128) INSERT failure, not a fabricated Go error, so PostgreSQL
	// aborts the subtransaction until the worker rolls back its metric savepoint.
	input.MetricName = strings.Repeat("x", 129)
	return r.recorder.RecordMetric(ctx, input)
}
