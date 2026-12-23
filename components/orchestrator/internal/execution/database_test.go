package execution

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	op "github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/widget"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/k8s"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

type databaseOperationKey struct{}

var executionDatabaseLoggerOnce sync.Once

// Every statement, FK, row lock and commit uses PostgreSQL. Hooks only control
// when a real lock statement/commit starts; they never synthesize SQL results.
type executionDatabase struct {
	*sqlx.DB
	beforeLock   func(context.Context, int) error
	beforeCommit func(context.Context) error
}

func (d *executionDatabase) Begin() (persistence.PersistenceTx, error) {
	return d.BeginContext(context.Background())
}

func (d *executionDatabase) BeginContext(ctx context.Context) (persistence.PersistenceTx, error) {
	tx, err := d.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &executionSQLTransaction{Transaction: &persistence.Transaction{Tx: tx}, db: d, ctx: ctx}, nil
}

func (*executionDatabase) RollbackUnlessCommitted(_ context.Context, tx persistence.PersistenceTx) bool {
	return tx.Rollback() == nil
}

type executionSQLTransaction struct {
	*persistence.Transaction
	db  *executionDatabase
	ctx context.Context
}

func (tx *executionSQLTransaction) GetContext(ctx context.Context, dest any, query string, args ...any) error {
	if strings.Contains(query, "FROM widgets") && strings.Contains(query, "FOR UPDATE") && tx.db.beforeLock != nil {
		var pid int
		if err := tx.Transaction.GetContext(ctx, &pid, `SELECT pg_backend_pid()`); err != nil {
			return err
		}
		if err := tx.db.beforeLock(ctx, pid); err != nil {
			return err
		}
	}
	return tx.Transaction.GetContext(ctx, dest, query, args...)
}

func (tx *executionSQLTransaction) Commit() error {
	if tx.db.beforeCommit != nil {
		if err := tx.db.beforeCommit(tx.ctx); err != nil {
			return err
		}
	}
	return tx.Transaction.Commit()
}

// Widget operations use the isolated fixture tables, including the same real
// widget FK and tenant predicates as production. Unused resolver methods remain
// unimplemented so these tests cannot accidentally exercise unrelated features.
type executionDatabaseWidgets struct {
	widget.WidgetSvc
	failCommit atomic.Bool
}

func (*executionDatabaseWidgets) GetByID(ctx context.Context, id string) (*model.Widget, error) {
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return nil, err
	}
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	var row struct {
		ID             string     `db:"id"`
		TenantID       string     `db:"tenant_id"`
		LastExecutedAt *time.Time `db:"last_executed_at"`
	}
	if err := db.GetContext(ctx, &row, `SELECT id, tenant_id, last_executed_at FROM widgets WHERE id=$1 AND tenant_id=$2`, id, tnt); err != nil {
		return nil, err
	}
	schedule := "* * * * *"
	return &model.Widget{ID: row.ID, TenantID: row.TenantID, Status: model.DeviceStatusActive, Schedule: &schedule, LastExecutedAt: row.LastExecutedAt}, nil
}

func (w *executionDatabaseWidgets) UpdateLastExecuted(ctx context.Context, id string) (time.Time, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if w.failCommit.Swap(false) {
		// This statement succeeds; PostgreSQL itself rejects the later COMMIT.
		if _, err := db.ExecContext(ctx, `INSERT INTO commit_failures(id) VALUES (1), (1)`); err != nil {
			return time.Time{}, err
		}
	}
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return time.Time{}, err
	}
	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `UPDATE widgets SET last_executed_at=$1 WHERE id=$2 AND tenant_id=$3`, now, id, tnt)
	return now, err
}

func (*executionDatabaseWidgets) Delete(ctx context.Context, id string) error {
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return err
	}
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM widgets WHERE id=$1 AND tenant_id=$2`, id, tnt)
	return err
}

// This client runs the actual k8s scheduler without making any network calls.
// A write can succeed while its acknowledgement fails, just like an interrupted
// Kubernetes response. Delete represents completed CR finalization/GC.
type executionApplicationClient struct {
	mu           sync.Mutex
	app          *op.Application
	writes       []string
	deletes      int
	beforeGet    func(context.Context) error
	beforeWrite  func(context.Context) error
	onDelete     func()
	failResponse atomic.Bool
}

func (c *executionApplicationClient) Get(ctx context.Context, name string, _ metav1.GetOptions) (*op.Application, error) {
	if c.beforeGet != nil {
		if err := c.beforeGet(ctx); err != nil {
			return nil, err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.app == nil {
		return nil, kubeerrors.NewNotFound(schema.GroupResource{Resource: "applications"}, name)
	}
	return c.app.DeepCopy(), nil
}

func (c *executionApplicationClient) write(ctx context.Context, app *op.Application) (*op.Application, error) {
	if c.beforeWrite != nil {
		if err := c.beforeWrite(ctx); err != nil {
			return nil, err
		}
	}
	c.mu.Lock()
	c.app = app.DeepCopy()
	c.app.UID = types.UID("synthetic-application")
	c.writes = append(c.writes, app.Spec.RunID)
	result := c.app.DeepCopy()
	c.mu.Unlock()
	if c.failResponse.Swap(false) {
		return nil, errors.New("synthetic response lost after successful Kubernetes write")
	}
	return result, nil
}

func (c *executionApplicationClient) Create(ctx context.Context, app *op.Application) (*op.Application, error) {
	return c.write(ctx, app)
}

func (c *executionApplicationClient) Update(ctx context.Context, app *op.Application) (*op.Application, error) {
	return c.write(ctx, app)
}

func (c *executionApplicationClient) Delete(context.Context, string, metav1.DeleteOptions) error {
	c.mu.Lock()
	c.app = nil
	c.deletes++
	c.mu.Unlock()
	if c.onDelete != nil {
		c.onDelete()
	}
	return nil
}

func (c *executionApplicationClient) observeReady() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.app.Status = op.ApplicationStatus{RunID: c.app.Spec.RunID, Phase: op.StateDeploymentReady}
}

type executionDatabaseFixture struct {
	db      *executionDatabase
	widgets *executionDatabaseWidgets
	client  *executionApplicationClient
	service *Service
	deleter *widget.Resolver
	ctx     context.Context
}

func newExecutionDatabaseFixture(t *testing.T) *executionDatabaseFixture {
	t.Helper()
	dsn := os.Getenv("APP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires APP_TEST_DATABASE_URL from disposable PostgreSQL (scripts/test-backlog-database.sh)")
	}
	executionDatabaseLoggerOnce.Do(func() {
		logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
	})
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.NotNil(t, u.User)
	require.Equal(t, "backlog_test", u.User.Username(), "only the disposable test-instance user is accepted")
	host := u.Query().Get("host")
	if host == "" {
		host = u.Hostname()
	}
	require.True(t, strings.HasPrefix(host, "/") || host == "localhost" || host == "127.0.0.1" || host == "::1", "only local disposable PostgreSQL is accepted")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admin, err := sqlx.ConnectContext(ctx, "postgres", dsn)
	require.NoError(t, err)
	fixtureSchema := "execution_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.ExecContext(ctx, `CREATE SCHEMA `+pq.QuoteIdentifier(fixtureSchema))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(fixtureSchema) + ` CASCADE`)
		if err != nil {
			t.Error(err)
		}
		_ = admin.Close()
	})
	query := u.Query()
	query.Set("search_path", fixtureSchema)
	u.RawQuery = query.Encode()
	db, err := sqlx.ConnectContext(ctx, "postgres", u.String())
	require.NoError(t, err)
	db.SetMaxOpenConns(8)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.ExecContext(ctx, `CREATE TABLE users(id uuid PRIMARY KEY);
		CREATE TABLE widgets(id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES users(id), last_executed_at timestamptz);
		CREATE TABLE commit_failures(id integer, UNIQUE(id) DEFERRABLE INITIALLY DEFERRED)`)
	require.NoError(t, err)
	migration, err := os.ReadFile("../../../database/migrations/20_widget_executions.up.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO users(id) VALUES ($1)`, testTenant)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO widgets(id, tenant_id) VALUES ($1, $2)`, testWidget, testTenant)
	require.NoError(t, err)
	f := &executionDatabaseFixture{db: &executionDatabase{DB: db}, widgets: &executionDatabaseWidgets{}, client: &executionApplicationClient{}, ctx: tenant.SaveToContext(context.Background(), testTenant)}
	scheduler := k8s.NewScheduler(f.client)
	f.service = NewService(f.db, f.widgets, scheduler, nil)
	f.deleter = widget.NewResolver(f.db, f.widgets, nil, scheduler, nil)
	return f
}

func (f *executionDatabaseFixture) enqueue(t *testing.T, age time.Duration) string {
	t.Helper()
	id := uuid.NewString()
	_, err := f.db.Exec(`INSERT INTO widget_executions(id, widget_id, tenant_id, status, trigger, source_code, workspace, created_at, updated_at)
		VALUES ($1, $2, $3, 'QUEUED', 'MANUAL', 'synthetic source', 'synthetic workspace', $4, $4)`, id, testWidget, testTenant, time.Now().Add(-age))
	require.NoError(t, err)
	return id
}

func (f *executionDatabaseFixture) run(t *testing.T) *Run {
	t.Helper()
	var runs []*Run
	require.NoError(t, f.db.Select(&runs, `SELECT * FROM widget_executions`))
	require.Len(t, runs, 1)
	return runs[0]
}

func (f *executionDatabaseFixture) assertReadyWithOneWrite(t *testing.T, id string) {
	t.Helper()
	f.client.observeReady()
	require.NoError(t, f.service.Reconcile(f.ctx))
	run := f.run(t)
	require.Equal(t, id, run.ID)
	require.Equal(t, "READY", run.Status)
	require.NotNil(t, run.SubmittedAt)
	f.client.mu.Lock()
	defer f.client.mu.Unlock()
	require.Equal(t, []string{id}, f.client.writes, "recovery must not replay an already accepted write or create a new run")
}

func awaitExecutionResult[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case result := <-ch:
		return result
	case <-timer.C:
		t.Fatal("timed out waiting for controlled execution")
		var zero T
		return zero
	}
}

func waitForExecutionRelease(ctx context.Context, release <-chan struct{}) error {
	select {
	case <-release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func assertExecutionLockBlocked(t *testing.T, db *sqlx.DB, pid int) {
	t.Helper()
	require.Eventually(t, func() bool {
		var blocked bool
		err := db.Get(&blocked, `SELECT cardinality(pg_blocking_pids($1)) > 0`, pid)
		return err == nil && blocked
	}, time.Second, 5*time.Millisecond, "expected a real PostgreSQL widget-row lock wait")
}

func TestDatabaseTriggerLockTimeoutDoesNotFailWorkerSubmission(t *testing.T) {
	f := newExecutionDatabaseFixture(t)
	triggerAtLock, workerAtWrite, releaseWorker := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(releaseWorker) }) })
	f.db.beforeLock = func(ctx context.Context, _ int) error {
		if ctx.Value(databaseOperationKey{}) == "trigger" {
			close(triggerAtLock) // The enqueue has already committed.
			return waitForExecutionRelease(ctx, workerAtWrite)
		}
		return nil
	}
	f.client.beforeWrite = func(ctx context.Context) error {
		close(workerAtWrite) // The worker holds the widget FOR UPDATE lock.
		return waitForExecutionRelease(ctx, releaseWorker)
	}
	type result struct {
		widget *model.Widget
		err    error
	}
	triggerDone := make(chan result, 1)
	go func() {
		w, err := f.service.Trigger(context.WithValue(f.ctx, databaseOperationKey{}, "trigger"), testWidget, "UPDATE", &k8s.Application{SourceCode: "synthetic source", Workspace: "synthetic workspace"})
		triggerDone <- result{w, err}
	}()
	awaitExecutionResult(t, triggerAtLock)
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.service.Reconcile(f.ctx) }()
	awaitExecutionResult(t, workerAtWrite)
	trigger := awaitExecutionResult(t, triggerDone)
	require.Nil(t, trigger.widget, "a lock timeout must not report successful submission")
	var pgErr *pq.Error
	require.ErrorAs(t, trigger.err, &pgErr)
	require.Equal(t, pq.ErrorCode("55P03"), pgErr.Code)
	run := f.run(t)
	require.Equal(t, "QUEUED", run.Status)
	require.Equal(t, "synthetic source", run.SourceCode)
	require.Equal(t, "synthetic workspace", run.Workspace)
	require.Nil(t, run.SubmittedAt)
	require.Nil(t, run.FinishedAt)
	releaseOnce.Do(func() { close(releaseWorker) })
	require.NoError(t, awaitExecutionResult(t, workerDone))
	f.assertReadyWithOneWrite(t, run.ID)
}

func TestDatabaseSlowSubmissionDoesNotBlockAnotherWidget(t *testing.T) {
	for _, otherTenant := range []string{testTenant, "33333333-3333-4333-8333-333333333333"} {
		t.Run(otherTenant, func(t *testing.T) {
			f := newExecutionDatabaseFixture(t)
			const otherWidget = "44444444-4444-4444-8444-444444444444"
			_, err := f.db.Exec(`INSERT INTO users(id) VALUES ($1) ON CONFLICT DO NOTHING`, otherTenant)
			require.NoError(t, err)
			_, err = f.db.Exec(`INSERT INTO widgets(id, tenant_id) VALUES ($1, $2)`, otherWidget, otherTenant)
			require.NoError(t, err)
			atCluster, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
			f.client.beforeGet = func(ctx context.Context) error {
				if ctx.Value(databaseOperationKey{}) == "slow" {
					close(atCluster)
					if err := waitForExecutionRelease(ctx, release); err != nil {
						return err
					}
					return errors.New("synthetic Kubernetes outage")
				}
				return nil
			}
			slowDone := make(chan error, 1)
			go func() {
				_, err := f.service.Trigger(context.WithValue(f.ctx, databaseOperationKey{}, "slow"), testWidget, "UPDATE", &k8s.Application{SourceCode: "slow source"})
				slowDone <- err
			}()
			awaitExecutionResult(t, atCluster)
			// The first trigger is still inside Kubernetes, holding its own widget
			// row lock. Another widget must enqueue and submit independently.
			ctx, cancel := context.WithTimeout(tenant.SaveToContext(context.Background(), otherTenant), 5*time.Second)
			defer cancel()
			widget, err := f.service.Trigger(ctx, otherWidget, "UPDATE", &k8s.Application{SourceCode: "other source"})
			releaseOnce.Do(func() { close(release) })
			require.ErrorContains(t, awaitExecutionResult(t, slowDone), "was queued")
			require.NoError(t, err)
			require.NotNil(t, widget.LastExecutedAt)
			var runs []Run
			require.NoError(t, f.db.Select(&runs, `SELECT * FROM widget_executions ORDER BY widget_id`))
			require.Len(t, runs, 2)
			require.Equal(t, testWidget, runs[0].WidgetID)
			require.Nil(t, runs[0].SubmittedAt)
			require.Equal(t, "slow source", runs[0].SourceCode)
			require.Equal(t, otherWidget, runs[1].WidgetID)
			require.Equal(t, otherTenant, runs[1].TenantID)
			require.NotNil(t, runs[1].SubmittedAt)
		})
	}
}

func TestDatabaseAmbiguousAcceptedWriteRecoversSameRun(t *testing.T) {
	for _, failure := range []string{"response", "commit"} {
		t.Run(failure, func(t *testing.T) {
			f := newExecutionDatabaseFixture(t)
			if failure == "response" {
				f.client.failResponse.Store(true)
			} else {
				f.widgets.failCommit.Store(true)
			}
			w, err := f.service.Trigger(f.ctx, testWidget, "UPDATE", &k8s.Application{SourceCode: "synthetic source", Workspace: "synthetic workspace"})
			require.Error(t, err)
			require.Nil(t, w, "an ambiguous response/commit must not report successful submission")
			if failure == "commit" {
				var pgErr *pq.Error
				require.ErrorAs(t, err, &pgErr)
				require.Equal(t, pq.ErrorCode("23505"), pgErr.Code, "must be a real deferred-constraint COMMIT failure")
			}
			run := f.run(t)
			require.Equal(t, "QUEUED", run.Status)
			require.Equal(t, "synthetic source", run.SourceCode)
			require.Equal(t, "synthetic workspace", run.Workspace)
			require.Nil(t, run.SubmittedAt)
			require.Nil(t, run.FinishedAt)
			var lastExecuted sql.NullTime
			require.NoError(t, f.db.Get(&lastExecuted, `SELECT last_executed_at FROM widgets WHERE id=$1`, testWidget))
			require.False(t, lastExecuted.Valid, "failed submission transaction must not persist its timestamp")
			require.NoError(t, f.service.Reconcile(f.ctx))
			recovered := f.run(t)
			require.Equal(t, run.ID, recovered.ID)
			require.NotNil(t, recovered.SubmittedAt)
			require.Equal(t, "QUEUED", recovered.Status, "acceptance is not controller readiness")
			require.Equal(t, run.SourceCode, recovered.SourceCode)
			f.assertReadyWithOneWrite(t, run.ID)
		})
	}
}

func TestDatabaseOldAmbiguousWriteIsCheckedBeforeSubmissionTimeout(t *testing.T) {
	f := newExecutionDatabaseFixture(t)
	id := f.enqueue(t, 21*time.Minute)
	_, err := f.client.Create(f.ctx, &op.Application{ObjectMeta: metav1.ObjectMeta{Name: testWidget}, Spec: op.ApplicationSpec{WidgetID: testWidget, TenantID: testTenant, RunID: id, SourceCode: "synthetic source"}})
	require.NoError(t, err)
	f.assertReadyWithOneWrite(t, id)
}

func TestDatabaseOldQueuedRunIsNotFailedOnUnavailableAPI(t *testing.T) {
	f := newExecutionDatabaseFixture(t)
	f.enqueue(t, 21*time.Minute)
	f.client.beforeGet = func(context.Context) error { return errors.New("synthetic API unavailable") }
	require.NoError(t, f.service.Reconcile(f.ctx))
	run := f.run(t)
	require.Equal(t, "QUEUED", run.Status)
	require.Equal(t, "synthetic source", run.SourceCode)
	require.Nil(t, run.FinishedAt)
}

func TestDatabaseAbsentQueuedRunStillHasBoundedSubmissionTimeout(t *testing.T) {
	f := newExecutionDatabaseFixture(t)
	f.enqueue(t, 21*time.Minute)
	require.NoError(t, f.service.Reconcile(f.ctx))
	require.Equal(t, "FAILED", f.run(t).Status)
	require.Empty(t, f.client.writes)
}

func TestDatabaseDeleteWaitsForWorkerBeforeClusterCleanup(t *testing.T) {
	f := newExecutionDatabaseFixture(t)
	f.enqueue(t, 0)
	f.client.app = &op.Application{ObjectMeta: metav1.ObjectMeta{Name: testWidget}, Spec: op.ApplicationSpec{WidgetID: testWidget, TenantID: testTenant, RunID: uuid.NewString(), SourceCode: "previous source"}}
	workerAtRead, releaseWorker, deleted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	deleteAtLock := make(chan int, 1)
	var readOnce, releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(releaseWorker) }) })
	f.client.beforeGet = func(ctx context.Context) error {
		var err error
		if ctx.Value(databaseOperationKey{}) == "worker" {
			readOnce.Do(func() {
				close(workerAtRead)
				err = waitForExecutionRelease(ctx, releaseWorker)
			})
		}
		return err
	}
	f.client.onDelete = func() { close(deleted) }
	f.db.beforeLock = func(ctx context.Context, pid int) error {
		if ctx.Value(databaseOperationKey{}) == "delete" {
			deleteAtLock <- pid
		}
		return nil
	}
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.service.Reconcile(context.WithValue(f.ctx, databaseOperationKey{}, "worker")) }()
	awaitExecutionResult(t, workerAtRead)
	deleteDone := make(chan error, 1)
	go func() {
		_, err := f.deleter.DeleteWidget(context.WithValue(f.ctx, databaseOperationKey{}, "delete"), testWidget)
		deleteDone <- err
	}()
	var pid int
	select {
	case pid = <-deleteAtLock:
	case <-deleted:
		t.Fatal("cluster deletion raced past the worker's widget lock")
	case <-time.After(5 * time.Second):
		t.Fatal("deletion never attempted the widget lock")
	}
	assertExecutionLockBlocked(t, f.db.DB, pid)
	select {
	case <-deleted:
		t.Fatal("cluster deletion raced past the worker's widget lock")
	default:
	}
	releaseOnce.Do(func() { close(releaseWorker) })
	require.NoError(t, awaitExecutionResult(t, workerDone))
	require.NoError(t, awaitExecutionResult(t, deleteDone))
	f.assertDeleted(t)
	f.client.mu.Lock()
	defer f.client.mu.Unlock()
	require.Len(t, f.client.writes, 1, "the winning worker must submit before deletion cleans it up")
}

func TestDatabaseDeleteRetainsWidgetLockUntilCommit(t *testing.T) {
	f := newExecutionDatabaseFixture(t)
	f.enqueue(t, 0)
	f.client.app = &op.Application{ObjectMeta: metav1.ObjectMeta{Name: testWidget}, Spec: op.ApplicationSpec{WidgetID: testWidget, TenantID: testTenant, RunID: uuid.NewString(), SourceCode: "previous source"}}
	deleteBeforeCommit, releaseDelete := make(chan struct{}), make(chan struct{})
	workerAtLock := make(chan int, 1)
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(releaseDelete) }) })
	f.db.beforeCommit = func(ctx context.Context) error {
		if ctx.Value(databaseOperationKey{}) == "delete" {
			close(deleteBeforeCommit) // Cluster cleanup and SQL DELETE both ran.
			return waitForExecutionRelease(ctx, releaseDelete)
		}
		return nil
	}
	f.db.beforeLock = func(ctx context.Context, pid int) error {
		if ctx.Value(databaseOperationKey{}) == "worker" {
			workerAtLock <- pid
		}
		return nil
	}
	deleteDone := make(chan error, 1)
	go func() {
		_, err := f.deleter.DeleteWidget(context.WithValue(f.ctx, databaseOperationKey{}, "delete"), testWidget)
		deleteDone <- err
	}()
	awaitExecutionResult(t, deleteBeforeCommit)
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.service.Reconcile(context.WithValue(f.ctx, databaseOperationKey{}, "worker")) }()
	pid := awaitExecutionResult(t, workerAtLock)
	assertExecutionLockBlocked(t, f.db.DB, pid)
	f.client.mu.Lock()
	writes := len(f.client.writes)
	f.client.mu.Unlock()
	require.Zero(t, writes, "a worker must not recreate the Application before deletion commits")
	releaseOnce.Do(func() { close(releaseDelete) })
	require.NoError(t, awaitExecutionResult(t, deleteDone))
	require.NoError(t, awaitExecutionResult(t, workerDone))
	f.assertDeleted(t)
	require.Empty(t, f.client.writes)
}

func (f *executionDatabaseFixture) assertDeleted(t *testing.T) {
	t.Helper()
	for _, table := range []string{"widgets", "widget_executions"} {
		var count int
		require.NoError(t, f.db.Get(&count, fmt.Sprintf(`SELECT count(*) FROM %s`, table)))
		require.Zero(t, count)
	}
	f.client.mu.Lock()
	defer f.client.mu.Unlock()
	require.Nil(t, f.client.app, "no Application may survive widget deletion")
	require.Equal(t, 1, f.client.deletes)
}
