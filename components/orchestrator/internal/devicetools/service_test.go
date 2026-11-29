package devicetools

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/metric"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stdout.Name()})
	os.Exit(m.Run())
}

type memoryStore struct {
	Store
	simulators  map[string]Simulator
	discoveries map[string]Discovery
	lastTenant  string
	reports     int
}

func newMemoryStore() *memoryStore {
	return &memoryStore{simulators: map[string]Simulator{}, discoveries: map[string]Discovery{}}
}

func (m *memoryStore) SaveSimulator(_ context.Context, s *Simulator, _ bool) error {
	m.simulators[s.ID] = *s
	return nil
}
func (m *memoryStore) GetSimulator(_ context.Context, tnt, id string) (*Simulator, error) {
	m.lastTenant = tnt
	s, ok := m.simulators[id]
	if !ok || s.TenantID != tnt {
		return nil, ErrNotFound
	}
	return &s, nil
}
func (m *memoryStore) ListSimulators(_ context.Context, tnt string) ([]*Simulator, error) {
	m.lastTenant = tnt
	items := make([]*Simulator, 0)
	for _, s := range m.simulators {
		if s.TenantID == tnt {
			copy := s
			items = append(items, &copy)
		}
	}
	return items, nil
}
func (m *memoryStore) DeleteSimulator(ctx context.Context, tnt, id string) error {
	if _, err := m.GetSimulator(ctx, tnt, id); err != nil {
		return err
	}
	delete(m.simulators, id)
	return nil
}
func (m *memoryStore) ClaimDue(_ context.Context, now time.Time) (*Simulator, error) {
	for _, s := range m.simulators {
		if s.State == Running && s.NextRunAt != nil && !s.NextRunAt.After(now) {
			copy := s
			return &copy, nil
		}
	}
	return nil, nil
}
func (m *memoryStore) FinishSample(_ context.Context, s *Simulator) error {
	stored := m.simulators[s.ID]
	if stored.State != Running {
		s.State = stored.State
		s.NextRunAt = stored.NextRunAt
	}
	m.simulators[s.ID] = *s
	return nil
}
func (m *memoryStore) HandleOperation(_ context.Context, tnt, id, state string, now time.Time) (bool, error) {
	handled := false
	for key, s := range m.simulators {
		if s.TenantID == tnt && s.DeviceID == id && s.SimulateOperations {
			s.State, s.NextRunAt = state, nil
			if state == Running {
				s.NextRunAt = &now
			}
			m.simulators[key] = s
			handled = true
		}
	}
	return handled, nil
}
func (m *memoryStore) ReportDiscoveries(_ context.Context, tnt string, items []*Discovery, _ time.Time) ([]*Discovery, error) {
	m.lastTenant, m.reports = tnt, m.reports+1
	for _, item := range items {
		m.discoveries[tnt+item.Fingerprint] = *item
	}
	return items, nil
}
func (m *memoryStore) ListDiscoveries(_ context.Context, tnt string, now time.Time) ([]*Discovery, error) {
	m.lastTenant = tnt
	items := make([]*Discovery, 0)
	for _, d := range m.discoveries {
		if d.TenantID == tnt && d.ExpiresAt.After(now) {
			copy := d
			items = append(items, &copy)
		}
	}
	return items, nil
}
func (m *memoryStore) DeleteDiscovery(_ context.Context, tnt, id string) error {
	m.lastTenant = tnt
	for key, d := range m.discoveries {
		if d.TenantID == tnt && d.ID == id {
			delete(m.discoveries, key)
			return nil
		}
	}
	return ErrNotFound
}

type fakeDevice struct{ tenant string }

func (d fakeDevice) GetByID(_ context.Context, id string) (*model.Device, error) {
	return &model.Device{ID: id, TenantID: d.tenant}, nil
}

type fakeMetric struct {
	inputs  []model.DeviceMetricInput
	tenants []string
	err     error
}

func (m *fakeMetric) RecordMetric(ctx context.Context, i model.DeviceMetricInput) (*model.DeviceMetric, error) {
	m.inputs = append(m.inputs, i)
	tnt, _ := tenant.LoadFromContext(ctx)
	m.tenants = append(m.tenants, tnt)
	return &model.DeviceMetric{}, m.err
}

type result int64

func (r result) LastInsertId() (int64, error) { return 0, nil }
func (r result) RowsAffected() (int64, error) { return int64(r), nil }

type fakeTx struct {
	testCommitHooks
	queries  []string
	args     [][]interface{}
	commits  int
	get      func(any, string, []interface{}) error
	selectFn func(any, string, []interface{}) error
}

func (t *fakeTx) Commit() error {
	if t.closed {
		return sql.ErrTxDone
	}
	t.commits++
	t.flush()
	return nil
}
func (t *fakeTx) Rollback() error {
	if t.closed {
		return sql.ErrTxDone
	}
	t.discard()
	return nil
}
func (t *fakeTx) ExecContext(_ context.Context, q string, args ...interface{}) (sql.Result, error) {
	t.queries = append(t.queries, q)
	t.args = append(t.args, args)
	t.track(q)
	return result(1), nil
}
func (t *fakeTx) NamedExecContext(ctx context.Context, q string, arg interface{}) (sql.Result, error) {
	return t.ExecContext(ctx, q, arg)
}
func (t *fakeTx) GetContext(_ context.Context, dest interface{}, q string, args ...interface{}) error {
	t.queries = append(t.queries, q)
	t.args = append(t.args, args)
	if t.get != nil {
		return t.get(dest, q, args)
	}
	return fmt.Errorf("unexpected GetContext")
}
func (t *fakeTx) SelectContext(_ context.Context, dest interface{}, q string, args ...interface{}) error {
	t.queries = append(t.queries, q)
	t.args = append(t.args, args)
	if t.selectFn != nil {
		return t.selectFn(dest, q, args)
	}
	return nil
}

type fakeTransactions struct {
	tx     *fakeTx
	begins int
}

func (d *fakeTransactions) Begin() (persistence.PersistenceTx, error) {
	d.begins++
	// Preserve query instrumentation, but each Begin gets a fresh callback scope.
	d.tx.testCommitHooks = testCommitHooks{}
	return d.tx, nil
}
func (*fakeTransactions) RollbackUnlessCommitted(_ context.Context, tx persistence.PersistenceTx) bool {
	return tx.Rollback() == nil
}
func (*fakeTransactions) PingContext(context.Context) error { return nil }
func (*fakeTransactions) Stats() sql.DBStats                { return sql.DBStats{} }

func testService(store Store, recorder MetricRecorder) (*Service, *fakeTransactions) {
	db := &fakeTransactions{tx: &fakeTx{}}
	s := NewService(db, store, fakeDevice{testTenant}, recorder)
	s.now = func() time.Time { return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC) }
	return s, db
}

func TestWorkspaceAuthorization(t *testing.T) {
	ctx := context.Background()
	require.Error(t, Authorize(ctx, false))
	u := &model.User{ID: testTenant, Role: model.RoleAdmin}
	ctx = workspace.Attach(ctx, u, &workspace.Workspace{ID: otherTenant, Role: model.RoleViewer})
	require.NoError(t, Authorize(ctx, false))
	require.Error(t, Authorize(ctx, true))
	u.Role = model.RoleViewer
	ctx = workspace.Attach(context.Background(), u, &workspace.Workspace{ID: otherTenant, Role: model.RoleOperator})
	require.NoError(t, Authorize(ctx, true))
	ctx = tenant.SaveToContext(ctx, testTenant)
	require.Error(t, Authorize(ctx, false))
	ctx = workspace.Attach(context.Background(), u, &workspace.Workspace{ID: testTenant, Role: model.RoleViewer, IsPersonal: true})
	require.NoError(t, Authorize(ctx, false))
	require.Error(t, Authorize(ctx, true))
}

func TestSimulatorCRUDIsolationAndStates(t *testing.T) {
	store := newMemoryStore()
	s, _ := testService(store, &fakeMetric{})
	ctx := tenant.SaveToContext(context.Background(), testTenant)
	_, err := s.CreateSimulator(context.Background(), validSimulator())
	require.Error(t, err)
	item, err := s.CreateSimulator(ctx, validSimulator())
	require.NoError(t, err)
	require.Equal(t, Stopped, item.State)
	item, err = s.SetSimulatorState(ctx, item.ID, Running)
	require.NoError(t, err)
	require.NotNil(t, item.NextRunAt)
	item.SampleCount = 12
	require.NoError(t, store.SaveSimulator(ctx, item, false))
	item, err = s.SetSimulatorState(ctx, item.ID, Paused)
	require.NoError(t, err)
	require.Equal(t, 12, item.SampleCount)
	require.Nil(t, item.NextRunAt)
	item, err = s.SetSimulatorState(ctx, item.ID, Running)
	require.NoError(t, err)
	require.Equal(t, 12, item.SampleCount)
	item, err = s.SetSimulatorState(ctx, item.ID, Stopped)
	require.NoError(t, err)
	require.Zero(t, item.SampleCount)
	_, err = s.SetSimulatorState(ctx, item.ID, "invalid")
	require.Error(t, err)
	foreign := tenant.SaveToContext(context.Background(), otherTenant)
	_, err = s.UpdateSimulator(foreign, item.ID, validSimulator())
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.SetSimulatorState(foreign, item.ID, Running)
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, s.DeleteSimulator(foreign, item.ID), ErrNotFound)
	items, err := s.ListSimulators(foreign)
	require.NoError(t, err)
	require.Empty(t, items)
	_, err = s.CreateSimulator(foreign, validSimulator())
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, s.DeleteSimulator(ctx, item.ID))
}

func TestDiscoveryDedupeBoundsTTLAndIsolation(t *testing.T) {
	store := newMemoryStore()
	s, _ := testService(store, &fakeMetric{})
	ctx := tenant.SaveToContext(context.Background(), testTenant)
	items, err := s.ReportDiscoveries(ctx, []DiscoveryInput{validDiscovery(), validDiscovery()})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, testTenant, store.lastTenant)
	require.Equal(t, s.now().Add(300*time.Second), items[0].ExpiresAt)
	foreign := tenant.SaveToContext(context.Background(), otherTenant)
	other, err := s.ListDiscoveries(foreign)
	require.NoError(t, err)
	require.Empty(t, other)
	require.ErrorIs(t, s.DeleteDiscovery(foreign, items[0].ID), ErrNotFound)
	_, err = s.ReportDiscoveries(ctx, make([]DiscoveryInput, MaxDiscoveryBatch+1))
	require.Error(t, err)
	invalid := validDiscovery()
	invalid.Address = "8.8.8.8"
	_, err = s.ReportDiscoveries(ctx, []DiscoveryInput{validDiscovery(), invalid})
	require.Error(t, err)
	require.Equal(t, 1, store.reports)
	s.now = func() time.Time { return items[0].ExpiresAt }
	items, err = s.ListDiscoveries(ctx)
	require.NoError(t, err)
	require.Empty(t, items)
}

func TestSimulatedOperationHandling(t *testing.T) {
	store := newMemoryStore()
	s, _ := testService(store, &fakeMetric{})
	ctx := tenant.SaveToContext(context.Background(), testTenant)
	item, err := s.CreateSimulator(ctx, validSimulator())
	require.NoError(t, err)
	handled, err := s.HandleDeviceOperation(ctx, testDevice, model.OperationTypeTurnOn)
	require.NoError(t, err)
	require.True(t, handled)
	require.Equal(t, Running, store.simulators[item.ID].State)
	handled, err = s.HandleDeviceOperation(ctx, testDevice, model.OperationTypeTurnOff)
	require.NoError(t, err)
	require.True(t, handled)
	require.Equal(t, Paused, store.simulators[item.ID].State)
	_, err = s.HandleDeviceOperation(ctx, testDevice, "INVALID")
	require.Error(t, err)
	foreign := tenant.SaveToContext(context.Background(), otherTenant)
	handled, err = s.HandleDeviceOperation(foreign, testDevice, model.OperationTypeTurnOn)
	require.Error(t, err)
	require.False(t, handled)
	item.SimulateOperations = false
	require.NoError(t, store.SaveSimulator(ctx, item, false))
	handled, err = s.HandleDeviceOperation(ctx, testDevice, model.OperationTypeTurnOn)
	require.NoError(t, err)
	require.False(t, handled)
}

func TestWorkerResumeFailureAndNoCatchup(t *testing.T) {
	store := newMemoryStore()
	recorder := &fakeMetric{}
	s, db := testService(store, recorder)
	ctx := tenant.SaveToContext(context.Background(), testTenant)
	item, err := s.CreateSimulator(ctx, validSimulator())
	require.NoError(t, err)
	item, err = s.SetSimulatorState(ctx, item.ID, Running)
	require.NoError(t, err)
	now := s.now()
	require.NoError(t, s.RunOnce(context.Background(), now))
	require.Len(t, recorder.inputs, 1)
	require.Equal(t, testTenant, recorder.tenants[0])
	require.Equal(t, 1, store.simulators[item.ID].SampleCount)
	require.NoError(t, s.RunOnce(context.Background(), now))
	require.Len(t, recorder.inputs, 1)
	// A fresh service has no in-memory schedules, but resumes persisted RUNNING config.
	restarted, _ := testService(store, recorder)
	require.NoError(t, restarted.RunOnce(context.Background(), now.Add(time.Hour)))
	require.Len(t, recorder.inputs, 2)
	require.Equal(t, 2, store.simulators[item.ID].SampleCount)
	recorder.err = errors.New("database failure with sensitive details")
	require.NoError(t, restarted.RunOnce(context.Background(), now.Add(time.Hour+time.Second)))
	stored := store.simulators[item.ID]
	require.Equal(t, 2, stored.SampleCount)
	require.NotNil(t, stored.LastError)
	require.NotContains(t, *stored.LastError, "sensitive")
	require.Equal(t, now.Add(time.Hour+2*time.Second), *stored.NextRunAt)
	recorder.err = nil
	require.NoError(t, restarted.RunOnce(context.Background(), *stored.NextRunAt))
	require.Equal(t, 3, store.simulators[item.ID].SampleCount)
	_, err = s.SetSimulatorState(ctx, item.ID, Paused)
	require.NoError(t, err)
	before := len(recorder.inputs)
	require.NoError(t, s.RunOnce(context.Background(), now.Add(2*time.Hour)))
	require.Len(t, recorder.inputs, before)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	begins := db.begins
	require.ErrorIs(t, s.RunOnce(cancelled, now), context.Canceled)
	require.Equal(t, begins, db.begins)
}

type recordingMetricRepo struct {
	metric.MetricRepository
	items []model.DeviceMetric
}

func (r *recordingMetricRepo) Create(_ context.Context, item model.DeviceMetric) error {
	r.items = append(r.items, item)
	return nil
}

type fixedUUID struct{}

func (fixedUUID) Generate() string { return "55555555-5555-4555-8555-555555555555" }

type evaluator struct{ count int }

func (e *evaluator) EvaluateMetric(context.Context, model.DeviceMetric) error { e.count++; return nil }

type publisher struct{ count int }

func (p *publisher) Publish(string, *model.DeviceMetric) { p.count++ }

func TestWorkerUsesSharedMetricAlertRuleAndSubscriptionPipeline(t *testing.T) {
	store := newMemoryStore()
	repo := &recordingMetricRepo{}
	shared := metric.NewService(repo, fixedUUID{})
	alerts, rules, pub := &evaluator{}, &evaluator{}, &publisher{}
	shared.SetAlertEvaluator(alerts)
	shared.SetRuleEvaluator(rules)
	shared.SetMetricPublisher(pub)
	s, db := testService(store, shared)
	db.tx.get = func(dest any, query string, args []interface{}) error {
		require.Contains(t, query, "devices WHERE id = $1 AND tenant_id = $2")
		require.Equal(t, testDevice, args[0])
		require.Equal(t, testTenant, args[1])
		*dest.(*bool) = true
		return nil
	}
	ctx := tenant.SaveToContext(context.Background(), testTenant)
	item, err := s.CreateSimulator(ctx, validSimulator())
	require.NoError(t, err)
	_, err = s.SetSimulatorState(ctx, item.ID, Running)
	require.NoError(t, err)
	require.NoError(t, s.RunOnce(context.Background(), s.now()))
	require.Len(t, repo.items, 1)
	require.Equal(t, testTenant, repo.items[0].TenantID)
	require.Equal(t, 1, alerts.count)
	require.Equal(t, 1, rules.count)
	require.Equal(t, 1, pub.count)
}

// Test adapters explicitly model the boundary they substitute: callbacks flush
// only on Commit, not on registration or an inner RELEASE SAVEPOINT. The real
// Transaction's behavior is independently tested with actual PostgreSQL.
type testCommitCallback struct {
	ctx  context.Context
	work func(context.Context)
}

type testCommitSavepoint struct {
	name  string
	count int
}

type testCommitHooks struct {
	closed     bool
	callbacks  []testCommitCallback
	savepoints []testCommitSavepoint
}

func (h *testCommitHooks) AfterCommit(ctx context.Context, work func(context.Context)) error {
	if h.closed {
		return sql.ErrTxDone
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if work == nil {
		return errors.New("callback is required")
	}
	h.callbacks = append(h.callbacks, testCommitCallback{ctx: persistence.DetachedContext(ctx), work: work})
	return nil
}

func (h *testCommitHooks) discard() {
	h.closed = true
	h.callbacks, h.savepoints = nil, nil
}

func (h *testCommitHooks) flush() {
	callbacks := h.callbacks
	h.discard()
	for _, callback := range callbacks {
		func() {
			ctx, cancel := context.WithTimeout(callback.ctx, 30*time.Second)
			defer cancel()
			callback.work(ctx)
		}()
	}
}

func (h *testCommitHooks) track(query string) {
	parts := strings.Fields(strings.ToUpper(strings.TrimSpace(query)))
	if len(parts) == 2 && parts[0] == "SAVEPOINT" {
		h.savepoints = append(h.savepoints, testCommitSavepoint{name: parts[1], count: len(h.callbacks)})
		return
	}
	rollback := len(parts) == 4 && parts[0] == "ROLLBACK" && parts[1] == "TO" && parts[2] == "SAVEPOINT"
	release := len(parts) == 3 && parts[0] == "RELEASE" && parts[1] == "SAVEPOINT"
	if !rollback && !release {
		return
	}
	name := parts[len(parts)-1]
	for i := len(h.savepoints) - 1; i >= 0; i-- {
		if h.savepoints[i].name != name {
			continue
		}
		if rollback {
			h.callbacks = h.callbacks[:h.savepoints[i].count]
			h.savepoints = h.savepoints[:i+1]
		} else {
			h.savepoints = h.savepoints[:i]
		}
		return
	}
}

func TestFakeTransactionCallbacksRequireCommitAndRespectRollback(t *testing.T) {
	tx := &fakeTx{}
	ctx := persistence.SaveToContext(context.Background(), tx)
	var called []string
	register := func(name string) {
		require.NoError(t, persistence.AfterCommit(ctx, func(work context.Context) {
			_, err := persistence.FromCtx(work)
			require.Error(t, err)
			called = append(called, name)
		}))
	}
	register("outer")
	_, err := tx.ExecContext(ctx, "SAVEPOINT simulator_metric")
	require.NoError(t, err)
	register("discarded")
	_, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT simulator_metric")
	require.NoError(t, err)
	register("retry")
	_, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT simulator_metric")
	require.NoError(t, err)
	require.Empty(t, called, "inner release must not emit side effects")
	require.NoError(t, tx.Commit())
	require.Equal(t, []string{"outer", "retry"}, called)
	require.ErrorIs(t, tx.Commit(), sql.ErrTxDone)
	tx = &fakeTx{}
	ctx = persistence.SaveToContext(context.Background(), tx)
	register("rolled back")
	require.NoError(t, tx.Rollback())
	require.Equal(t, []string{"outer", "retry"}, called)
}

func TestRepositoryTenantFiltersAndWorkerClaim(t *testing.T) {
	tx := &fakeTx{get: func(dest any, q string, _ []interface{}) error {
		if strings.Contains(q, "count(*)") {
			*dest.(*int) = 0
			return nil
		}
		return sql.ErrNoRows
	}}
	ctx := persistence.SaveToContext(context.Background(), tx)
	repo := NewRepository()
	_, err := repo.ListSimulators(ctx, testTenant)
	require.NoError(t, err)
	_, err = repo.GetSimulator(ctx, testTenant, testSimulator)
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, repo.DeleteSimulator(ctx, testTenant, testSimulator))
	_, err = repo.ListDiscoveries(ctx, testTenant, time.Now())
	require.NoError(t, err)
	require.NoError(t, repo.DeleteDiscovery(ctx, testTenant, testSimulator))
	for n, q := range tx.queries {
		require.Contains(t, q, "tenant_id=$1")
		require.Equal(t, testTenant, tx.args[n][0])
	}
	item, err := repo.ClaimDue(ctx, time.Now())
	require.NoError(t, err)
	require.Nil(t, item)
	require.Contains(t, tx.queries[len(tx.queries)-1], "FOR UPDATE SKIP LOCKED")
	s := &Simulator{SimulatorInput: validSimulator(), ID: testSimulator, TenantID: testTenant}
	require.NoError(t, repo.SaveSimulator(ctx, s, true))
	require.Contains(t, tx.queries[len(tx.queries)-1], "id=:device_id AND tenant_id=:tenant_id")
	require.NoError(t, repo.FinishSample(ctx, s))
	require.Contains(t, tx.queries[len(tx.queries)-1], "CASE WHEN state='RUNNING'")
}

func TestRepositoryQuotasAndScopedDiscoveryUpsert(t *testing.T) {
	tx := &fakeTx{}
	tx.get = func(dest any, q string, _ []interface{}) error {
		if strings.Contains(q, "device_simulators") && strings.Contains(q, "count(*)") {
			*dest.(*int) = MaxSimulators
			return nil
		}
		return fmt.Errorf("unexpected query")
	}
	ctx := persistence.SaveToContext(context.Background(), tx)
	repo := NewRepository()
	simulator := &Simulator{SimulatorInput: validSimulator(), ID: testSimulator, TenantID: testTenant}
	require.ErrorContains(t, repo.SaveSimulator(ctx, simulator, true), "simulator limit")
	item := &Discovery{DiscoveryInput: validDiscovery(), ID: testSimulator, TenantID: testTenant}
	exists := true
	tx.get = func(dest any, q string, _ []interface{}) error {
		switch {
		case strings.Contains(q, "count(*)"):
			*dest.(*int) = MaxDiscoveries
		case strings.Contains(q, "EXISTS"):
			*dest.(*bool) = exists
		default:
			*dest.(*Discovery) = *item
		}
		return nil
	}
	items, err := repo.ReportDiscoveries(ctx, testTenant, []*Discovery{item}, time.Now())
	require.NoError(t, err)
	require.Len(t, items, 1)
	upsert := ""
	for _, q := range tx.queries {
		if strings.Contains(q, "ON CONFLICT") {
			upsert = q
		}
	}
	require.Contains(t, upsert, "ON CONFLICT (tenant_id,fingerprint)")
	require.NotContains(t, upsert, "id=EXCLUDED.id")
	exists = false
	_, err = repo.ReportDiscoveries(ctx, testTenant, []*Discovery{item}, time.Now())
	require.ErrorContains(t, err, "discovery limit")
}

type endlessDueStore struct {
	Store
	finished int
}

func (*endlessDueStore) ClaimDue(_ context.Context, now time.Time) (*Simulator, error) {
	return &Simulator{SimulatorInput: validSimulator(), ID: testSimulator, TenantID: testTenant, State: Running, NextRunAt: &now}, nil
}
func (s *endlessDueStore) FinishSample(context.Context, *Simulator) error { s.finished++; return nil }

func TestWorkerPassHasHardSampleBound(t *testing.T) {
	store := &endlessDueStore{}
	recorder := &fakeMetric{}
	s, _ := testService(store, recorder)
	require.NoError(t, s.RunOnce(context.Background(), s.now()))
	require.Equal(t, MaxSimulators, store.finished)
	require.Len(t, recorder.inputs, MaxSimulators)
}

type commandOnMetric struct{ tools *Service }

func (m commandOnMetric) RecordMetric(ctx context.Context, _ model.DeviceMetricInput) (*model.DeviceMetric, error) {
	_, err := m.tools.HandleDeviceOperation(ctx, testDevice, model.OperationTypeTurnOff)
	return &model.DeviceMetric{}, err
}

func TestWorkerDoesNotOverwriteRuleTriggeredPause(t *testing.T) {
	store := newMemoryStore()
	s, _ := testService(store, nil)
	s.metrics = commandOnMetric{tools: s}
	ctx := tenant.SaveToContext(context.Background(), testTenant)
	item, err := s.CreateSimulator(ctx, validSimulator())
	require.NoError(t, err)
	_, err = s.SetSimulatorState(ctx, item.ID, Running)
	require.NoError(t, err)
	require.NoError(t, s.RunOnce(context.Background(), s.now()))
	stored := store.simulators[item.ID]
	require.Equal(t, Paused, stored.State)
	require.Nil(t, stored.NextRunAt)
	require.Equal(t, 1, stored.SampleCount)
}
