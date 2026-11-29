package execution

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/k8s"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/pagination"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
)

const testTenant = "11111111-1111-4111-8111-111111111111"
const testWidget = "22222222-2222-4222-8222-222222222222"

type memoryRepo struct{ runs map[string]*Run }

func (m *memoryRepo) Touch(_ context.Context, r *Run) error {
	if stored := m.runs[r.ID]; stored != nil {
		stored.UpdatedAt = time.Now()
	}
	return nil
}

func (m *memoryRepo) Insert(_ context.Context, r *Run) error { c := *r; m.runs[r.ID] = &c; return nil }
func (m *memoryRepo) Save(_ context.Context, r *Run) error {
	if stored := m.runs[r.ID]; stored != nil && (stored.Status == "FAILED" || stored.Status == "SUPERSEDED") {
		return nil
	}
	c := *r
	m.runs[r.ID] = &c
	return nil
}
func (m *memoryRepo) Get(_ context.Context, tnt, w, id string) (*Run, error) {
	r := m.runs[id]
	if r == nil || r.TenantID != tnt || r.WidgetID != w {
		return nil, sql.ErrNoRows
	}
	c := *r
	return &c, nil
}
func (m *memoryRepo) List(context.Context, string, string, int, string) ([]*Run, *pagination.Page, int, error) {
	return nil, &pagination.Page{}, len(m.runs), nil
}
func (m *memoryRepo) Pending(_ context.Context, _ int) ([]*Run, error) {
	out := []*Run{}
	for _, r := range m.runs {
		if r.Status != "FAILED" && r.Status != "SUPERSEDED" {
			c := *r
			out = append(out, &c)
		}
	}
	return out, nil
}

type memoryDB struct {
	repo    *memoryRepo
	commits int
}

func (d *memoryDB) Begin() (persistence.PersistenceTx, error) { return &memoryTx{db: d}, nil }
func (*memoryDB) RollbackUnlessCommitted(context.Context, persistence.PersistenceTx) bool {
	return false
}
func (*memoryDB) PingContext(context.Context) error { return nil }
func (*memoryDB) Stats() sql.DBStats                { return sql.DBStats{} }

type memoryTx struct{ db *memoryDB }

func (tx *memoryTx) Commit() error { tx.db.commits++; return nil }
func (*memoryTx) Rollback() error  { return nil }
func (tx *memoryTx) GetContext(_ context.Context, dest interface{}, query string, args ...interface{}) error {
	if strings.Contains(query, "FOR UPDATE") {
		*(dest.(*string)) = args[0].(string)
		return nil
	}
	if strings.Contains(query, "SELECT EXISTS") {
		newer := false
		for _, r := range tx.db.repo.runs {
			if r.WidgetID == args[0] && r.TenantID == args[1] && (r.CreatedAt.After(args[2].(time.Time)) || r.CreatedAt.Equal(args[2].(time.Time)) && r.ID > args[3].(string)) {
				newer = true
			}
		}
		*(dest.(*bool)) = newer
		return nil
	}
	return fmt.Errorf("unexpected query %s", query)
}
func (*memoryTx) SelectContext(context.Context, interface{}, string, ...interface{}) error {
	return errors.New("unexpected select")
}
func (*memoryTx) NamedExecContext(context.Context, string, interface{}) (sql.Result, error) {
	return nil, errors.New("unexpected named exec")
}
func (*memoryTx) ExecContext(context.Context, string, ...interface{}) (sql.Result, error) {
	return nil, nil
}

type widgetsStub struct{ calls int }

func (w *widgetsStub) GetByID(ctx context.Context, id string) (*model.Widget, error) {
	w.calls++
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil || tnt != testTenant || id != testWidget {
		return nil, errors.New("widget not found")
	}
	schedule := "* * * * *"
	return &model.Widget{ID: id, TenantID: tnt, Status: model.DeviceStatusActive, Schedule: &schedule}, nil
}
func (*widgetsStub) UpdateLastExecuted(context.Context, string) (time.Time, error) {
	return time.Now(), nil
}

type schedulerStub struct {
	app       *k8s.Application
	submitted []*k8s.Application
	fail      bool
	onSubmit  func()
}

func (s *schedulerStub) GetApplication(context.Context, string) (*k8s.Application, error) {
	if s.app == nil {
		return nil, errors.New("missing")
	}
	c := *s.app
	return &c, nil
}
func (s *schedulerStub) Schedule(_ context.Context, app *k8s.Application) (string, error) {
	if s.onSubmit != nil {
		s.onSubmit()
	}
	if s.fail {
		return "", errors.New("unavailable")
	}
	c := *app
	s.app = &c
	s.submitted = append(s.submitted, &c)
	return "uid", nil
}

type logsStub struct {
	output string
	calls  int
}

func (l *logsStub) ReadLogs(ctx context.Context, tnt, w, id string, tail int) (string, error) {
	l.calls++
	scope, _ := tenant.LoadFromContext(ctx)
	if scope != tnt {
		return "", errors.New("scope mismatch")
	}
	return l.output, nil
}

func setup(t *testing.T) (*Service, *memoryRepo, *schedulerStub, *logsStub, context.Context) {
	t.Helper()
	repo := &memoryRepo{runs: map[string]*Run{}}
	db := &memoryDB{repo: repo}
	scheduler := &schedulerStub{app: &k8s.Application{WidgetID: testWidget, SourceCode: "console.log('widget')", Workspace: "workspace"}}
	logs := &logsStub{}
	svc := NewService(db, &widgetsStub{}, scheduler, logs)
	svc.repo = repo
	return svc, repo, scheduler, logs, tenant.SaveToContext(context.Background(), testTenant)
}

func TestTriggerPersistsBeforeKubernetesAndRepeatCreatesNewID(t *testing.T) {
	svc, repo, sched, _, ctx := setup(t)
	sched.onSubmit = func() {
		if len(repo.runs) == 0 {
			t.Fatal("Kubernetes contacted before durable enqueue")
		}
		for _, r := range repo.runs {
			if r.Status != "QUEUED" {
				t.Fatal("unexpected status before submit")
			}
		}
	}
	for i := 0; i < 2; i++ {
		widget, err := svc.Trigger(ctx, testWidget, "MANUAL", nil)
		if err != nil {
			t.Fatal(err)
		}
		if widget.LastExecutedAt == nil {
			t.Fatal("trigger timestamp not persisted")
		}
	}
	if len(sched.submitted) != 2 || sched.submitted[0].RunID == sched.submitted[1].RunID {
		t.Fatal("repeat run did not change spec execution ID")
	}
	if len(repo.runs) != 2 || sched.submitted[1].Workspace != "workspace" {
		t.Fatal("history/workspace lost")
	}
}

func TestFailedSubmissionRemainsQueuedForRecovery(t *testing.T) {
	svc, repo, sched, _, ctx := setup(t)
	sched.fail = true
	if _, err := svc.Trigger(ctx, testWidget, "SCHEDULED", nil); err == nil {
		t.Fatal("submission failure hidden")
	}
	for _, run := range repo.runs {
		if run.Status != "QUEUED" || run.FinishedAt != nil || run.SubmittedAt != nil || run.SourceCode == "" {
			t.Fatal("ambiguous submission lost its recoverable source")
		}
	}
	sched.fail = false
	if err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if len(repo.runs) != 1 || len(sched.submitted) != 1 || repo.runs[sched.app.RunID].SubmittedAt == nil {
		t.Fatal("recovery did not submit the original queued execution")
	}
}

func TestWorkerReportsDeploymentReadyAndPreservesPreviousOutput(t *testing.T) {
	svc, repo, sched, logs, ctx := setup(t)
	if _, err := svc.Trigger(ctx, testWidget, "MANUAL", nil); err != nil {
		t.Fatal(err)
	}
	id := sched.app.RunID
	sched.app.ObservedRunID = id
	sched.app.Phase = "Deployment Ready"
	logs.output = "hello\npassword=private\n"
	if err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if repo.runs[id].Status != "READY" || !strings.Contains(repo.runs[id].Message, "completion is not tracked") || strings.Contains(repo.runs[id].Output, "private") {
		t.Fatalf("incorrect ready status/output: %+v", repo.runs[id])
	}
	if _, err := svc.Trigger(ctx, testWidget, "MANUAL", nil); err != nil {
		t.Fatal(err)
	}
	logs.output = ""
	if err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if repo.runs[id].Status != "SUPERSEDED" || !strings.Contains(repo.runs[id].Output, "hello") {
		t.Fatal("previous output lost on replacement")
	}
}

func TestOwnershipAndLimitsPrecedeClusterLogs(t *testing.T) {
	svc, repo, _, logs, ctx := setup(t)
	run := &Run{ID: "33333333-3333-4333-8333-333333333333", WidgetID: testWidget, TenantID: testTenant}
	_ = repo.Insert(ctx, run)
	other := tenant.SaveToContext(ctx, "44444444-4444-4444-8444-444444444444")
	if _, err := svc.Logs(other, testWidget, run.ID, 200); err == nil {
		t.Fatal("other tenant read logs")
	}
	if _, err := svc.Logs(ctx, testWidget, run.ID, 1001); err == nil {
		t.Fatal("unbounded tail accepted")
	}
	if _, _, _, err := svc.List(ctx, testWidget, 101, ""); err == nil {
		t.Fatal("unbounded history page accepted")
	}
	if logs.calls != 0 {
		t.Fatal("Kubernetes touched before ownership/limit validation")
	}
}

func TestQueuedCrashRecoveryUsesSameRunAndDoesNotOverwriteNewerRun(t *testing.T) {
	svc, repo, sched, _, ctx := setup(t)
	now := time.Now()
	older := &Run{ID: "33333333-3333-4333-8333-333333333333", WidgetID: testWidget, TenantID: testTenant, Status: "QUEUED", CreatedAt: now.Add(-time.Minute), SourceCode: "old"}
	newer := &Run{ID: "44444444-4444-4444-8444-444444444444", WidgetID: testWidget, TenantID: testTenant, Status: "QUEUED", CreatedAt: now, SourceCode: "new"}
	_ = repo.Insert(ctx, older)
	_ = repo.Insert(ctx, newer)
	if err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if repo.runs[older.ID].Status != "SUPERSEDED" || sched.app.RunID != newer.ID || sched.app.SourceCode != "new" {
		t.Fatal("delayed queued run overwrote newer source")
	}
	if err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sched.submitted) != 1 {
		t.Fatal("recovery resubmitted a new execution")
	}
}

func TestCursorAndRedactionBounds(t *testing.T) {
	run := &Run{ID: "33333333-3333-4333-8333-333333333333", CreatedAt: time.Now().UTC()}
	c, err := decodeCursor(encodeCursor(run))
	if err != nil || c.ID != run.ID || !c.Time.Equal(run.CreatedAt) {
		t.Fatal("cursor roundtrip failed")
	}
	if _, err := decodeCursor(strings.Repeat("x", 513)); err == nil {
		t.Fatal("unbounded cursor accepted")
	}
	input := "safe\nAuthorization: Bearer private\n{\"apiKey\":\"private\"}\n-----BEGIN PRIVATE KEY-----\nprivate\n-----END PRIVATE KEY-----\nhttps://user:private@example.com\neyJabc.def.ghi"
	if strings.Contains(Redact(input), "private") || !strings.Contains(Redact(input), "safe") {
		t.Fatal("credential material not redacted")
	}
	if len(tailOutput(strings.Repeat("x", MaxLogBytes*2), 200)) > MaxLogBytes {
		t.Fatal("unbounded log output")
	}
}

func TestCanceledLifecycleStopsWithoutEnqueue(t *testing.T) {
	svc, repo, scheduler, _, ctx := setup(t)
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.Trigger(ctx, testWidget, "MANUAL", nil); err == nil {
		t.Fatal("canceled trigger accepted")
	}
	done := make(chan struct{})
	go func() { svc.Start(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop on lifecycle cancellation")
	}
	if len(repo.runs) != 0 || len(scheduler.submitted) != 0 {
		t.Fatal("canceled lifecycle scheduled external work")
	}
}
