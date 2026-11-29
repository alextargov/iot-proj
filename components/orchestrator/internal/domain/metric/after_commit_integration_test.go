//go:build integration

package metric_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/devicetools"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/alert"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/device"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/host"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/metric"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/rule"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	internaluuid "github.com/alextargov/iot-proj/components/orchestrator/internal/uuid"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

var effectLogger sync.Once

// Fixed public qualifiers are redirected into the isolated migrated schema.
// Every query, commit, savepoint and callback uses actual PostgreSQL; only the
// external delivery boundaries are observation sinks (no HTTP/SMTP/hardware).
type effectTransactions struct {
	*sqlx.DB
	schema string
}

func (d *effectTransactions) Begin() (persistence.PersistenceTx, error) {
	return d.BeginContext(context.Background())
}
func (d *effectTransactions) BeginContext(ctx context.Context) (persistence.PersistenceTx, error) {
	tx, err := d.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &effectSQLTx{Transaction: &persistence.Transaction{Tx: tx}, schema: d.schema}, nil
}
func (*effectTransactions) RollbackUnlessCommitted(_ context.Context, tx persistence.PersistenceTx) bool {
	return tx.Rollback() == nil
}

type effectSQLTx struct {
	*persistence.Transaction
	schema string
}

func (tx *effectSQLTx) query(query string) string {
	return strings.ReplaceAll(query, "public.", pq.QuoteIdentifier(tx.schema)+".")
}
func (tx *effectSQLTx) GetContext(ctx context.Context, dest any, query string, args ...any) error {
	return tx.Transaction.GetContext(ctx, dest, tx.query(query), args...)
}
func (tx *effectSQLTx) SelectContext(ctx context.Context, dest any, query string, args ...any) error {
	return tx.Transaction.SelectContext(ctx, dest, tx.query(query), args...)
}
func (tx *effectSQLTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return tx.Transaction.ExecContext(ctx, tx.query(query), args...)
}
func (tx *effectSQLTx) NamedExecContext(ctx context.Context, query string, arg any) (sql.Result, error) {
	return tx.Transaction.NamedExecContext(ctx, tx.query(query), arg)
}

type effectObservation struct {
	kind string
	err  error
}

type effectSink struct {
	db       *sqlx.DB
	tenantID string
	deviceID string
	events   chan effectObservation
}

func (s *effectSink) observe(ctx context.Context, kind string, needsTx bool) error {
	var err error
	if tnt, tenantErr := tenant.LoadFromContext(ctx); tenantErr != nil || tnt != s.tenantID {
		err = errors.New("external work lost the selected tenant")
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	} else if _, bounded := ctx.Deadline(); !bounded {
		err = errors.New("external work has no deadline")
	}
	op, txErr := persistence.FromCtx(ctx)
	if needsTx && txErr != nil {
		err = errors.New("device/integration action has no fresh transaction")
	} else if !needsTx && txErr == nil {
		err = errors.New("notification retained the ingestion transaction")
	}
	var count int
	query := `SELECT count(*) FROM device_metrics WHERE device_id=$1`
	if needsTx && txErr == nil {
		if getErr := op.GetContext(ctx, &count, query, s.deviceID); getErr != nil {
			err = getErr
		}
	} else if getErr := s.db.GetContext(ctx, &count, query, s.deviceID); getErr != nil {
		err = getErr
	}
	if count == 0 {
		err = errors.New("external work ran before sample commit")
	}
	s.events <- effectObservation{kind, err}
	return err
}
func (s *effectSink) Send(ctx context.Context, _ model.AlertNotification, _ *model.AlertRule, _ *model.Device, _ map[string]float64) error {
	return s.observe(ctx, "alert", false)
}
func (s *effectSink) SendEmail(ctx context.Context, _ []string, _, _ string) error {
	return s.observe(ctx, "rule notification", false)
}
func (s *effectSink) SendWebhook(ctx context.Context, _, _ string, _ map[string]string, _ interface{}) error {
	return s.observe(ctx, "rule notification", false)
}
func (s *effectSink) SendOperation(ctx context.Context, _ string, _ model.OperationType) error {
	return s.observe(ctx, "device", true)
}
func (s *effectSink) Invoke(ctx context.Context, _ string, _ map[string]interface{}) (bool, error) {
	return true, s.observe(ctx, "integration", true)
}
func (s *effectSink) Publish(_ string, item *model.DeviceMetric) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var count int
	err := s.db.GetContext(ctx, &count, `SELECT count(*) FROM device_metrics WHERE id=$1`, item.ID)
	if count != 1 && err == nil {
		err = errors.New("metric was published before its commit")
	}
	s.events <- effectObservation{"publish", err}
}

type finishSampleStore struct {
	devicetools.Store
	before func(context.Context)
	fail   string
}

func (s *finishSampleStore) FinishSample(ctx context.Context, item *devicetools.Simulator) error {
	if s.before != nil {
		s.before(ctx)
	}
	if err := s.Store.FinishSample(ctx, item); err != nil {
		return err
	}
	if s.fail == "finish" {
		return errors.New("injected FinishSample failure")
	}
	if s.fail == "commit" {
		op, _ := persistence.FromCtx(ctx)
		// This real deferred FK violation surfaces only in SQL Commit.
		_, err := op.ExecContext(ctx, `INSERT INTO deferred_effect_child(parent_id) VALUES (999)`)
		return err
	}
	return nil
}

type effectFixture struct {
	db       *sqlx.DB
	txs      *effectTransactions
	tenantID string
	deviceID string
	metrics  interface {
		RecordMetric(context.Context, model.DeviceMetricInput) (*model.DeviceMetric, error)
		RecordMetricWithTenant(context.Context, model.DeviceMetricInput, string) (*model.DeviceMetric, error)
		RecordMetrics(context.Context, []model.DeviceMetricInput) error
	}
	tools *devicetools.Service
	store *finishSampleStore
	sink  *effectSink
	simID string
}

func newEffectFixture(t *testing.T) *effectFixture {
	t.Helper()
	dsn := os.Getenv("APP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires explicitly disposable APP_TEST_DATABASE_URL")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	hostname := u.Hostname()
	require.True(t, hostname == "127.0.0.1" || hostname == "localhost" || hostname == "::1" || strings.HasPrefix(u.Query().Get("host"), "/"), "only a disposable local database is allowed")
	effectLogger.Do(func() {
		logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
	})
	admin, err := sqlx.Connect("postgres", dsn)
	require.NoError(t, err)
	schema := "postcommit_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(`CREATE SCHEMA ` + pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(schema) + ` CASCADE`)
		require.NoError(t, err)
		require.NoError(t, admin.Close())
	})
	q := u.Query()
	q.Set("options", "-csearch_path="+schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	db.SetMaxOpenConns(8)
	files, err := filepath.Glob("../../../../database/migrations/*.up.sql")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	version := func(path string) int { v, _ := strconv.Atoi(strings.Split(filepath.Base(path), "_")[0]); return v }
	sort.Slice(files, func(i, j int) bool { return version(files[i]) < version(files[j]) })
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, "migration %s", file)
	}
	_, err = db.Exec(`CREATE TABLE deferred_effect_parent(id int PRIMARY KEY);
		CREATE TABLE deferred_effect_child(parent_id int REFERENCES deferred_effect_parent(id) DEFERRABLE INITIALLY DEFERRED)`)
	require.NoError(t, err)
	f := &effectFixture{db: db, txs: &effectTransactions{DB: db, schema: schema}, tenantID: uuid.NewString(), deviceID: uuid.NewString()}
	f.sink = &effectSink{db: db, tenantID: f.tenantID, deviceID: f.deviceID, events: make(chan effectObservation, 32)}
	modelID, integrationID := uuid.NewString(), uuid.NewString()
	_, err = db.Exec(`INSERT INTO users(id,username,password,role) VALUES ($1,$2,'synthetic','ADMIN')`, f.tenantID, "postcommit-"+f.tenantID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO data_models(id,tenant_id,name,description,schema) VALUES ($1,$2,'fixture','','{}')`, modelID, f.tenantID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO devices(id,tenant_id,name,data_model_id,status) VALUES ($1,$2,'fixture',$3,'ACTIVE')`, f.deviceID, f.tenantID, modelID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO integrations(id,tenant_id,name,type,endpoint) VALUES ($1,$2,'fixture','WEBHOOK','https://unused.invalid')`, integrationID, f.tenantID)
	require.NoError(t, err)
	uuids := internaluuid.NewService()
	devices := device.NewService(device.NewRepository(device.NewConverter(host.NewConverter(), auth.NewConverter())), uuids, nil, nil)
	metricRepo := metric.NewRepository(metric.NewConverter())
	metricSvc := metric.NewService(metricRepo, uuids)
	alertSvc := alert.NewService(alert.NewRepository(alert.NewConverter()), metricRepo, devices, f.sink, uuids)
	ruleSvc := rule.NewService(rule.NewRepository(rule.NewConverter()), metricRepo, f.sink, f.sink, f.sink, f.txs, uuids)
	metricSvc.SetAlertEvaluator(alertSvc)
	metricSvc.SetRuleEvaluator(ruleSvc)
	metricSvc.SetMetricPublisher(f.sink)
	f.metrics = metricSvc
	f.store = &finishSampleStore{Store: devicetools.NewRepository()}
	f.tools = devicetools.NewService(f.txs, f.store, devices, metricSvc)
	tx, err := f.txs.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	ctx := tenant.SaveToContext(persistence.SaveToContext(context.Background(), tx), f.tenantID)
	// Seed existing persisted configurations directly. The regression exercises
	// real rule/alert repositories and evaluation, independently of CRUD helpers.
	alertID, ruleID := uuid.NewString(), uuid.NewString()
	_, err = tx.ExecContext(ctx, `INSERT INTO alert_rules(id,tenant_id,device_id,name) VALUES ($1,$2,$3,'alert')`, alertID, f.tenantID, f.deviceID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO alert_conditions(id,alert_rule_id,group_id,metric_name,operator,threshold) VALUES ($1,$2,1,'temperature','GT',0)`, uuid.NewString(), alertID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO alert_notifications(id,alert_rule_id,type,config) VALUES ($1,$2,'webhook','{}')`, uuid.NewString(), alertID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO automation_rules(id,tenant_id,device_id,name) VALUES ($1,$2,$3,'rule')`, ruleID, f.tenantID, f.deviceID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO rule_conditions(id,rule_id,group_id,metric_name,operator,threshold) VALUES ($1,$2,1,'temperature','GT',0)`, uuid.NewString(), ruleID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO rule_actions(id,rule_id,seq_order,action_type,operation) VALUES ($1,$2,1,'DEVICE_OPERATION','TURN_OFF')`, uuid.NewString(), ruleID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO rule_actions(id,rule_id,seq_order,action_type,notification_type,notification_config) VALUES ($1,$2,2,'NOTIFICATION','webhook','{}')`, uuid.NewString(), ruleID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO rule_actions(id,rule_id,seq_order,action_type,integration_id) VALUES ($1,$2,3,'INTEGRATION',$3)`, uuid.NewString(), ruleID, integrationID)
	require.NoError(t, err)
	simulator, err := f.tools.CreateSimulator(ctx, devicetools.SimulatorInput{DeviceID: f.deviceID, Name: "fixture", MetricName: "temperature", Pattern: "CONSTANT", MinValue: 25, MaxValue: 25, IntervalSeconds: 1, PeriodSeconds: 2})
	require.NoError(t, err)
	f.simID = simulator.ID
	_, err = f.tools.SetSimulatorState(ctx, f.simID, devicetools.Running)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	return f
}

func assertNoEffects(t *testing.T, sink *effectSink) {
	t.Helper()
	select {
	case event := <-sink.events:
		t.Fatalf("side effect before successful commit: %+v", event)
	default:
	}
}

func receiveEffects(t *testing.T, sink *effectSink, expected map[string]int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	count := 0
	for _, n := range expected {
		count += n
	}
	actual := map[string]int{}
	for i := 0; i < count; i++ {
		select {
		case event := <-sink.events:
			require.NoError(t, event.err, event.kind)
			actual[event.kind]++
		case <-ctx.Done():
			t.Fatalf("missing committed effects: got %v, expected %v", actual, expected)
		}
	}
	require.Equal(t, expected, actual)
	assertNoEffects(t, sink)
}

func TestSimulatorPostCommitEffectsFinishFailureAndRetry(t *testing.T) {
	for _, failure := range []string{"finish", "commit"} {
		t.Run(failure, func(t *testing.T) {
			f := newEffectFixture(t)
			f.store.before = func(ctx context.Context) {
				assertNoEffects(t, f.sink)
				op, err := persistence.FromCtx(ctx)
				require.NoError(t, err)
				var count int
				require.NoError(t, op.GetContext(ctx, &count, `SELECT count(*) FROM alert_events WHERE tenant_id=$1`, f.tenantID))
				require.Equal(t, 1, count, "alert evaluation must remain in the uncommitted sample transaction")
				require.NoError(t, op.GetContext(ctx, &count, `SELECT count(*) FROM automation_rules WHERE tenant_id=$1 AND last_triggered_at IS NOT NULL`, f.tenantID))
				require.Equal(t, 1, count, "rule cooldown must be stored before commit")
			}
			f.store.fail = failure
			now := time.Now().UTC().Add(time.Second)
			require.Error(t, f.tools.RunOnce(context.Background(), now))
			assertNoEffects(t, f.sink)
			for _, table := range []string{"device_metrics", "alert_events"} {
				var count int
				require.NoError(t, f.db.Get(&count, "SELECT count(*) FROM "+table))
				require.Zero(t, count)
			}
			var count int
			require.NoError(t, f.db.Get(&count, `SELECT sample_count FROM device_simulators WHERE id=$1`, f.simID))
			require.Zero(t, count)
			require.NoError(t, f.db.Get(&count, `SELECT count(*) FROM automation_rules WHERE last_triggered_at IS NOT NULL`))
			require.Zero(t, count)
			f.store.fail = ""
			require.NoError(t, f.tools.RunOnce(context.Background(), now))
			receiveEffects(t, f.sink, map[string]int{"publish": 1, "alert": 1, "device": 1, "rule notification": 1, "integration": 1})
			require.NoError(t, f.db.Get(&count, `SELECT sample_count FROM device_simulators WHERE id=$1`, f.simID))
			require.Equal(t, 1, count)
			require.NoError(t, f.tools.RunOnce(context.Background(), now))
			assertNoEffects(t, f.sink)
		})
	}
}

func TestMetricPostCommitSavepointRollbackAndBatch(t *testing.T) {
	f := newEffectFixture(t)
	tx, err := f.txs.Begin()
	require.NoError(t, err)
	ctx := tenant.SaveToContext(persistence.SaveToContext(context.Background(), tx), f.tenantID)
	_, err = tx.ExecContext(ctx, `SAVEPOINT simulator_metric`)
	require.NoError(t, err)
	_, err = f.metrics.RecordMetric(ctx, model.DeviceMetricInput{DeviceID: f.deviceID, MetricName: "temperature", MetricValue: 25})
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT simulator_metric`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `RELEASE SAVEPOINT simulator_metric`)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(), "outer error/schedule transaction may still commit")
	assertNoEffects(t, f.sink)
	for _, commit := range []bool{false, true} {
		tx, err := f.txs.Begin()
		require.NoError(t, err)
		ctx := tenant.SaveToContext(persistence.SaveToContext(context.Background(), tx), f.tenantID)
		require.NoError(t, f.metrics.RecordMetrics(ctx, []model.DeviceMetricInput{
			{DeviceID: f.deviceID, MetricName: "batch-a", MetricValue: 1},
			{DeviceID: f.deviceID, MetricName: "batch-b", MetricValue: 2},
		}))
		assertNoEffects(t, f.sink)
		if commit {
			require.NoError(t, tx.Commit())
			receiveEffects(t, f.sink, map[string]int{"publish": 2})
		} else {
			require.NoError(t, tx.Rollback())
			assertNoEffects(t, f.sink)
		}
	}
}

func TestRESTMetricPostCommitNotificationTiming(t *testing.T) {
	f := newEffectFixture(t)
	tx, err := f.txs.Begin()
	require.NoError(t, err)
	ctx := tenant.SaveToContext(persistence.SaveToContext(context.Background(), tx), f.tenantID)
	_, err = f.metrics.RecordMetricWithTenant(ctx, model.DeviceMetricInput{DeviceID: f.deviceID, MetricName: "temperature", MetricValue: 25}, f.tenantID)
	require.NoError(t, err)
	assertNoEffects(t, f.sink)
	require.NoError(t, tx.Commit())
	receiveEffects(t, f.sink, map[string]int{"publish": 1, "alert": 1})
}

func TestMetricEffectsRejectRawTransactions(t *testing.T) {
	f := newEffectFixture(t)
	tx, err := f.db.Beginx()
	require.NoError(t, err)
	defer tx.Rollback()
	ctx := tenant.SaveToContext(persistence.SaveToContext(context.Background(), tx), f.tenantID)
	_, err = f.metrics.RecordMetric(ctx, model.DeviceMetricInput{DeviceID: f.deviceID, MetricName: "temperature", MetricValue: 25})
	require.ErrorContains(t, err, "post-commit")
	assertNoEffects(t, f.sink)
	var count int
	require.NoError(t, tx.Get(&count, `SELECT count(*) FROM device_metrics`))
	require.Zero(t, count, fmt.Sprintf("unsupported adapter must fail before recording, got %d", count))
}

type rejectedRecordedMetric struct {
	recorder interface {
		RecordMetric(context.Context, model.DeviceMetricInput) (*model.DeviceMetric, error)
	}
}

func (r rejectedRecordedMetric) RecordMetric(ctx context.Context, input model.DeviceMetricInput) (*model.DeviceMetric, error) {
	item, err := r.recorder.RecordMetric(ctx, input)
	if err != nil {
		return nil, err
	}
	op, _ := persistence.FromCtx(ctx)
	// Fail after every effect has been queued. The worker recovers the SQL
	// savepoint and commits its error/schedule state, not the rejected sample.
	_, err = op.ExecContext(ctx, `SELECT nonexistent_postcommit_fixture_column FROM device_metrics`)
	return item, err
}

func TestSimulatorPostCommitRejectedMetricSavepointAndRetry(t *testing.T) {
	f := newEffectFixture(t)
	uuids := internaluuid.NewService()
	devices := device.NewService(device.NewRepository(device.NewConverter(host.NewConverter(), auth.NewConverter())), uuids, nil, nil)
	rejected := devicetools.NewService(f.txs, f.store, devices, rejectedRecordedMetric{recorder: f.metrics})
	now := time.Now().UTC().Add(time.Second)
	require.NoError(t, rejected.RunOnce(context.Background(), now))
	assertNoEffects(t, f.sink)
	var count int
	require.NoError(t, f.db.Get(&count, `SELECT count(*) FROM device_metrics`))
	require.Zero(t, count)
	require.NoError(t, f.db.Get(&count, `SELECT count(*) FROM alert_events`))
	require.Zero(t, count)
	var item devicetools.Simulator
	require.NoError(t, f.db.Get(&item, `SELECT sample_count,last_error,next_run_at FROM device_simulators WHERE id=$1`, f.simID))
	require.Zero(t, item.SampleCount)
	require.NotNil(t, item.LastError)
	require.NotNil(t, item.NextRunAt)
	require.NoError(t, f.tools.RunOnce(context.Background(), *item.NextRunAt))
	receiveEffects(t, f.sink, map[string]int{"publish": 1, "alert": 1, "device": 1, "rule notification": 1, "integration": 1})
}
