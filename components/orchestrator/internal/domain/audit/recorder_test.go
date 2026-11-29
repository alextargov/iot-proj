package audit

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	gqlgen "github.com/99designs/gqlgen/graphql"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/user"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestMain(m *testing.M) {
	logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
	os.Exit(m.Run())
}

type recorderTx struct {
	persistence.PersistenceOp
	committed  bool
	rolledBack bool
}

func (t *recorderTx) Commit() error   { t.committed = true; return nil }
func (t *recorderTx) Rollback() error { t.rolledBack = true; return nil }

type recorderDB struct {
	persistence.Transactioner
	tx       *recorderTx
	beginErr error
}

func (d *recorderDB) Begin() (persistence.PersistenceTx, error) { return d.tx, d.beginErr }
func (d *recorderDB) RollbackUnlessCommitted(_ context.Context, tx persistence.PersistenceTx) bool {
	if !d.tx.committed {
		_ = tx.Rollback()
		return true
	}
	return false
}

type recordingSink struct {
	inputs []*model.AuditLogInput
	ctx    context.Context
	err    error
}

func (s *recordingSink) LogOperation(ctx context.Context, input *model.AuditLogInput) error {
	s.ctx = ctx
	s.inputs = append(s.inputs, input)
	return s.err
}

func mutationContext(object, name string, args map[string]any) context.Context {
	ctx := context.WithValue(context.Background(), user.UserContextKey, &model.User{ID: "11111111-1111-4111-8111-111111111111", Username: "operator"})
	ctx = tenant.SaveToContext(ctx, "22222222-2222-4222-8222-222222222222")
	return gqlgen.WithFieldContext(ctx, &gqlgen.FieldContext{
		Object: object, Args: args,
		Field: gqlgen.CollectedField{Field: &ast.Field{Name: name, Alias: "alias"}},
	})
}

func TestRecorderMutationUsesFreshTransactionAndNeverSerializesSecrets(t *testing.T) {
	newTx := &recorderTx{}
	sink := &recordingSink{}
	r := NewRecorder(&recorderDB{tx: newTx}, sink)
	ctx := mutationContext("Mutation", "createDevice", map[string]any{"input": map[string]any{"password": "secret-password", "privateKey": "secret-key"}})
	oldTx := &recorderTx{committed: true}
	ctx = persistence.SaveToContext(ctx, oldTx)
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	result := &struct{ ID, Token string }{ID: "33333333-3333-4333-8333-333333333333", Token: "secret-token"}
	got, err := r.AroundFields(ctx, func(context.Context) (any, error) { return result, nil })
	if err != nil || got != result || len(sink.inputs) != 1 || !newTx.committed {
		t.Fatalf("mutation/audit result mismatch: %v", err)
	}
	input := sink.inputs[0]
	if input.Status != model.AuditStatusSuccess || input.Action != model.AuditActionCreate || input.ResourceType != "Device" || input.ResourceID == nil || *input.ResourceID != result.ID {
		t.Fatalf("incorrect audit metadata: %+v", input)
	}
	if strings.Contains(string(input.Details), "secret") || string(input.Details) != `{"operation":"createDevice"}` {
		t.Fatalf("sensitive audit details: %s", input.Details)
	}
	op, err := persistence.FromCtx(sink.ctx)
	if err != nil || op != newTx {
		t.Fatal("audit reused business transaction")
	}
}

func TestRecorderFailureIsSanitizedAndDoesNotReplaceBusinessError(t *testing.T) {
	tx := &recorderTx{}
	sink := &recordingSink{}
	r := NewRecorder(&recorderDB{tx: tx}, sink)
	failure := errors.New("password=secret; internal SQL details")
	_, err := r.AroundFields(mutationContext("Mutation", "updateDevice", map[string]any{"id": "not-a-uuid"}), func(context.Context) (any, error) { return nil, failure })
	if err != failure || len(sink.inputs) != 1 || !tx.committed {
		t.Fatal("business failure was not audited")
	}
	input := sink.inputs[0]
	if input.Status != model.AuditStatusFailure || input.ResourceID != nil || input.ErrorMessage == nil || *input.ErrorMessage != "operation failed" {
		t.Fatalf("failure leaked details: %+v", input)
	}
}

func TestRecorderIgnoresQueriesAndNestedFields(t *testing.T) {
	sink := &recordingSink{}
	r := NewRecorder(&recorderDB{tx: &recorderTx{}}, sink)
	for _, object := range []string{"Query", "Device", "Subscription"} {
		_, _ = r.AroundFields(mutationContext(object, "name", nil), func(context.Context) (any, error) { return "name", nil })
	}
	if len(sink.inputs) != 0 {
		t.Fatal("non-mutation was recorded")
	}
}

func TestRecorderStoreFailureRollsBackWithoutChangingResponse(t *testing.T) {
	tx := &recorderTx{}
	sink := &recordingSink{err: errors.New("unavailable")}
	r := NewRecorder(&recorderDB{tx: tx}, sink)
	got, err := r.AroundFields(mutationContext("Mutation", "deleteDevice", nil), func(context.Context) (any, error) { return "deleted", nil })
	if got != "deleted" || err != nil || tx.committed || !tx.rolledBack {
		t.Fatal("audit failure affected business result or did not roll back")
	}
}

func TestCreationAuditUsesReturnedResourceRatherThanSourceOrParent(t *testing.T) {
	for _, operation := range []string{"cloneDevice", "cloneWidget", "addDashboardWidget"} {
		t.Run(operation, func(t *testing.T) {
			sink := &recordingSink{}
			r := NewRecorder(&recorderDB{tx: &recorderTx{}}, sink)
			args := map[string]any{"id": "33333333-3333-4333-8333-333333333333"}
			if operation == "addDashboardWidget" {
				args = map[string]any{"layoutId": "33333333-3333-4333-8333-333333333333"}
			}
			created := &struct{ ID string }{ID: "44444444-4444-4444-8444-444444444444"}
			_, err := r.AroundFields(mutationContext("Mutation", operation, args), func(context.Context) (any, error) { return created, nil })
			if err != nil || len(sink.inputs) != 1 || sink.inputs[0].ResourceID == nil || *sink.inputs[0].ResourceID != created.ID {
				t.Fatalf("creation points to wrong resource: %+v", sink.inputs)
			}
		})
	}
}

func TestOrganizationAuditScopeFollowsSuccessfulTargetOnly(t *testing.T) {
	for _, success := range []bool{true, false} {
		sink := &recordingSink{}
		r := NewRecorder(&recorderDB{tx: &recorderTx{}}, sink)
		target := "33333333-3333-4333-8333-333333333333"
		ctx := mutationContext("Mutation", "updateOrganizationMemberRole", map[string]any{"organizationId": target})
		_, _ = r.AroundFields(ctx, func(context.Context) (any, error) {
			if !success {
				return nil, errors.New("access denied")
			}
			return &struct{ ID string }{ID: target}, nil
		})
		want := "22222222-2222-4222-8222-222222222222"
		if success {
			want = target
		}
		if len(sink.inputs) != 1 || sink.inputs[0].TenantID != want {
			t.Fatalf("incorrect audit destination: %+v", sink.inputs)
		}
	}
}
