package widget_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/widget"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/execution"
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
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var sourceDatabaseLoggerOnce sync.Once

func sourceTestDB(t *testing.T) (*sqlx.DB, context.Context) {
	t.Helper()
	dsn := os.Getenv("APP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires migrations through 25 on disposable PostgreSQL (scripts/test-backlog-database.sh)")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.NotNil(t, u.User)
	require.Equal(t, "backlog_test", u.User.Username(), "only the disposable test-instance user is accepted")
	host := u.Query().Get("host")
	if host == "" {
		host = u.Hostname()
	}
	require.True(t, strings.HasPrefix(host, "/") || host == "localhost" || host == "127.0.0.1" || host == "::1", "only local disposable PostgreSQL is accepted")
	sourceDatabaseLoggerOnce.Do(func() {
		logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	db, err := sqlx.ConnectContext(ctx, "postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db, ctx
}

type sourceUUID struct{}

func (sourceUUID) Generate() string { return uuid.NewString() }

// All CRUD fixtures live in an outer transaction and are rolled back. This uses
// the real migrated tables and production repository, not a reduced SQL schema.
func TestDatabaseWidgetSourceScopedCRUDCloneAndLists(t *testing.T) {
	db, ctx := sourceTestDB(t)
	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	owner, foreign, deviceID, dataModelID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	_, err = tx.ExecContext(ctx, `INSERT INTO users(id,username,password,role) VALUES
		($1,$2,'synthetic','ADMIN'),($3,$4,'synthetic','ADMIN')`, owner, "source-"+owner, foreign, "source-"+foreign)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO data_models(id,tenant_id,name,description,schema) VALUES ($1,$2,'Source fixture','','{}')`, dataModelID, owner)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO devices(id,tenant_id,name,status,data_model_id,tags) VALUES ($1,$2,'Source fixture','INITIAL',$3,'[]')`, deviceID, owner, dataModelID)
	require.NoError(t, err)
	base := persistence.SaveToContext(ctx, tx)
	selected := tenant.SaveToContext(base, owner)
	foreignCtx := tenant.SaveToContext(base, foreign)
	r := widget.NewRepository(widget.NewConverter())
	s := widget.NewService(r, sourceUUID{})
	schedule := "*/5 * * * *"
	input := model.WidgetInput{Name: "Starter fixture", Status: model.DeviceStatusInactive, Schedule: &schedule,
		Code: "console.log('stored 温度');\n", Workspace: `<xml xmlns="https://developers.google.com/blockly/xml"><block type="text_print"/></xml>`, DeviceIDs: []string{deviceID}}
	id, err := s.Create(selected, input)
	require.NoError(t, err)
	w, err := s.GetByID(selected, id)
	require.NoError(t, err)
	require.Equal(t, input.Code, w.Code)
	require.Equal(t, input.Workspace, w.Workspace)
	require.Equal(t, input.DeviceIDs, w.DeviceIDs)
	require.Nil(t, w.LastExecutedAt)
	createdAt := *w.CreatedAt
	lastExecuted := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	require.NoError(t, r.UpdateLastExecuted(selected, id, lastExecuted))
	input.Code, input.Workspace = "console.log('fresh saved source');", "<xml><block type=\"text\"/></xml>"
	require.NoError(t, s.Update(selected, id, input))
	w, err = s.GetByID(selected, id)
	require.NoError(t, err)
	require.Equal(t, input.Code, w.Code)
	require.Equal(t, input.Workspace, w.Workspace)
	require.Equal(t, createdAt, *w.CreatedAt)
	require.WithinDuration(t, lastExecuted, *w.LastExecutedAt, time.Microsecond)
	_, err = s.GetByID(foreignCtx, id)
	require.Error(t, err)
	_, err = s.Clone(foreignCtx, id)
	require.Error(t, err)
	attack := *w
	attack.Code, attack.Workspace = "foreign write", "foreign workspace"
	// Even an entity claiming the owner tenant cannot override caller scope.
	require.Error(t, r.Update(foreignCtx, attack))
	unchanged, err := s.GetByID(selected, id)
	require.NoError(t, err)
	require.Equal(t, w.Code, unchanged.Code)
	require.Equal(t, w.Workspace, unchanged.Workspace)
	require.Equal(t, *w.UpdatedAt, *unchanged.UpdatedAt)
	cloneID, err := s.Clone(selected, id)
	require.NoError(t, err)
	clone, err := s.GetByID(selected, cloneID)
	require.NoError(t, err)
	require.Equal(t, input.Code, clone.Code)
	require.Equal(t, input.Workspace, clone.Workspace)
	require.Equal(t, input.DeviceIDs, clone.DeviceIDs)
	require.Equal(t, schedule, *clone.Schedule)
	require.Equal(t, model.DeviceStatusInactive, clone.Status)
	require.Nil(t, clone.LastExecutedAt)
	all, err := s.ListAll(selected)
	require.NoError(t, err)
	require.Len(t, all, 2)
	byID, err := r.ListByIDs(selected, owner, []string{id, cloneID})
	require.NoError(t, err)
	require.Len(t, byID, 2)
	page, _, count, err := s.ListPage(selected, 10, "")
	require.NoError(t, err)
	require.Equal(t, 2, count)
	scheduled, err := s.GetScheduledWidgets(selected)
	require.NoError(t, err)
	for _, list := range [][]*model.Widget{all, byID, page, scheduled} {
		seen := 0
		for _, item := range list {
			if item.ID == id || item.ID == cloneID {
				seen++
				require.Equal(t, input.Code, item.Code)
				require.Equal(t, input.Workspace, item.Workspace)
			}
		}
		require.Equal(t, 2, seen)
	}
	empty, err := s.ListAll(foreignCtx)
	require.NoError(t, err)
	require.Empty(t, empty)
	// Empty draft saves are supported and persist, rather than retaining old CR source.
	input.Code, input.Workspace = "", ""
	require.NoError(t, s.Update(selected, id, input))
	w, err = s.GetByID(selected, id)
	require.NoError(t, err)
	require.Empty(t, w.Code)
	require.Empty(t, w.Workspace)
	require.NoError(t, tx.Rollback())
	var leftovers int
	require.NoError(t, db.GetContext(ctx, &leftovers, `SELECT count(*) FROM users WHERE id IN ($1,$2)`, owner, foreign))
	require.Zero(t, leftovers)
}

func TestDatabaseWidgetSourceMigrationDefaultsByteChecksAndRollback(t *testing.T) {
	db, ctx := sourceTestDB(t)
	conn, err := db.Connx(ctx)
	require.NoError(t, err)
	defer conn.Close()
	fixture := pq.QuoteIdentifier("widget_source_" + strings.ReplaceAll(uuid.NewString(), "-", ""))
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `ROLLBACK; SET search_path TO public; DROP SCHEMA IF EXISTS `+fixture+` CASCADE`)
	}()
	_, err = conn.ExecContext(ctx, `CREATE SCHEMA `+fixture+`; SET search_path TO `+fixture+`;
		CREATE TABLE widgets(id integer PRIMARY KEY); INSERT INTO widgets(id) VALUES (1)`)
	require.NoError(t, err)
	up, err := os.ReadFile("../../../../database/migrations/25_widget_source.up.sql")
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, string(up))
	require.NoError(t, err)
	var source struct {
		Code      string `db:"code"`
		Workspace string `db:"workspace"`
	}
	require.NoError(t, conn.GetContext(ctx, &source, `SELECT code,workspace FROM widgets WHERE id=1`))
	require.Empty(t, source.Code)
	require.Empty(t, source.Workspace)
	boundary := strings.Repeat("é", 1048576/2)
	_, err = conn.ExecContext(ctx, `BEGIN`)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, `UPDATE widgets SET code=$1,workspace=$1 WHERE id=1`, boundary)
	require.NoError(t, err, "1 MiB is allowed for each field")
	for _, column := range []string{"code", "workspace"} {
		for _, value := range []any{boundary + "a", nil} {
			_, err = conn.ExecContext(ctx, `SAVEPOINT source_check`)
			require.NoError(t, err)
			_, err = conn.ExecContext(ctx, `UPDATE widgets SET `+column+`=$1 WHERE id=1`, value)
			var pgErr *pq.Error
			require.ErrorAs(t, err, &pgErr)
			if value == nil {
				require.Equal(t, pq.ErrorCode("23502"), pgErr.Code)
			} else {
				require.Equal(t, pq.ErrorCode("23514"), pgErr.Code, "limit counts UTF-8 bytes, not characters")
			}
			_, err = conn.ExecContext(ctx, `ROLLBACK TO SAVEPOINT source_check; RELEASE SAVEPOINT source_check`)
			require.NoError(t, err)
		}
	}
	_, err = conn.ExecContext(ctx, `COMMIT`)
	require.NoError(t, err)
	down, err := os.ReadFile("../../../../database/migrations/25_widget_source.down.sql")
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, string(down))
	require.NoError(t, err)
	var id int
	require.NoError(t, conn.GetContext(ctx, &id, `SELECT id FROM widgets`))
	require.Equal(t, 1, id, "down removes source, not widget history")
	var columns []string
	require.NoError(t, conn.SelectContext(ctx, &columns, `SELECT column_name FROM information_schema.columns WHERE table_schema=$1 AND table_name='widgets'`, strings.Trim(fixture, `"`)))
	require.Equal(t, []string{"id"}, columns)
}

type sourceTransactions struct{ *sqlx.DB }

func (d *sourceTransactions) Begin() (persistence.PersistenceTx, error) {
	return d.BeginContext(context.Background())
}

func (d *sourceTransactions) BeginContext(ctx context.Context) (persistence.PersistenceTx, error) {
	tx, err := d.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &persistence.Transaction{Tx: tx}, nil
}

func (*sourceTransactions) RollbackUnlessCommitted(_ context.Context, tx persistence.PersistenceTx) bool {
	return tx.Rollback() == nil
}

type sourceApplicationScheduler struct {
	app       *k8s.Application
	reads     int
	submitted []*k8s.Application
}

func (s *sourceApplicationScheduler) GetApplication(_ context.Context, id string) (*k8s.Application, error) {
	s.reads++
	if s.app == nil {
		return nil, kubeerrors.NewNotFound(schema.GroupResource{Resource: "applications"}, id)
	}
	copy := *s.app
	return &copy, nil
}

func (s *sourceApplicationScheduler) Schedule(_ context.Context, app *k8s.Application) (string, error) {
	copy := *app
	s.app = &copy
	s.submitted = append(s.submitted, &copy)
	return "synthetic-uid", nil
}

func TestDatabaseSeedStyleWidgetManualTriggerUsesStoredSource(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(map[bool]string{false: "initial-NotFound", true: "stale-CR"}[stale], func(t *testing.T) {
			db, ctx := sourceTestDB(t)
			owner, id := uuid.NewString(), uuid.NewString()
			// Only these synthetic rows are committed, to exercise the actual
			// execution enqueue, row lock, submission and timestamp transactions.
			t.Cleanup(func() {
				_, err := db.Exec(`DELETE FROM widgets WHERE id=$1 AND tenant_id=$2`, id, owner)
				require.NoError(t, err)
				_, err = db.Exec(`DELETE FROM users WHERE id=$1`, owner)
				require.NoError(t, err)
			})
			_, err := db.ExecContext(ctx, `INSERT INTO users(id,username,password,role) VALUES ($1,$2,'synthetic','ADMIN')`, owner, "source-"+owner)
			require.NoError(t, err)
			code, workspace := "console.log('seed-style source');", `<xml><block type="text_print"/></xml>`
			_, err = db.ExecContext(ctx, `INSERT INTO widgets(id,tenant_id,name,status,code,workspace) VALUES ($1,$2,'Starter fixture','INACTIVE',$3,$4)`, id, owner, code, workspace)
			require.NoError(t, err)
			scheduler := &sourceApplicationScheduler{}
			if stale {
				scheduler.app = &k8s.Application{SourceCode: "stale source", Workspace: "stale workspace"}
			}
			svc := widget.NewService(widget.NewRepository(widget.NewConverter()), sourceUUID{})
			runner := execution.NewService(&sourceTransactions{DB: db}, svc, scheduler, nil)
			selected := tenant.SaveToContext(ctx, owner)
			var initialRuns int
			require.NoError(t, db.GetContext(ctx, &initialRuns, `SELECT count(*) FROM widget_executions WHERE widget_id=$1`, id))
			require.Zero(t, initialRuns, "inserting an inactive starter does not execute it")
			result, err := runner.Trigger(selected, id, "MANUAL", nil)
			require.NoError(t, err)
			require.Equal(t, model.DeviceStatusInactive, result.Status)
			require.Equal(t, code, result.Code)
			require.Equal(t, workspace, result.Workspace)
			require.NotNil(t, result.LastExecutedAt)
			require.Equal(t, 1, scheduler.reads, "NotFound/stale CR is consulted only for submission recovery")
			require.Len(t, scheduler.submitted, 1)
			app := scheduler.submitted[0]
			require.Equal(t, code, app.SourceCode)
			require.Equal(t, workspace, app.Workspace)
			require.Equal(t, owner, app.TenantID)
			var run execution.Run
			require.NoError(t, db.GetContext(ctx, &run, `SELECT * FROM widget_executions WHERE widget_id=$1 AND tenant_id=$2`, id, owner))
			require.Equal(t, app.RunID, run.ID)
			require.Equal(t, "MANUAL", run.Trigger)
			require.Equal(t, code, run.SourceCode)
			require.Equal(t, workspace, run.Workspace)
			require.NotNil(t, run.SubmittedAt)
			require.WithinDuration(t, *result.LastExecutedAt, *run.SubmittedAt, time.Microsecond)
			var persisted widget.Entity
			require.NoError(t, db.GetContext(ctx, &persisted, `SELECT * FROM widgets WHERE id=$1`, id))
			require.Equal(t, code, persisted.Code)
			require.Equal(t, workspace, persisted.Workspace)
			// The existing widgets timestamp column has no time zone. Preserve
			// its wall-clock storage contract; executions use timestamptz above.
			at := result.LastExecutedAt
			wallClock := time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), at.Second(), at.Nanosecond(), time.UTC)
			require.WithinDuration(t, wallClock, *persisted.LastExecutedAt, time.Microsecond)
		})
	}
}
