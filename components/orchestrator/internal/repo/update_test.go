package repo

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/resource"
)

type updateResult int64

func (r updateResult) RowsAffected() (int64, error) { return int64(r), nil }
func (r updateResult) LastInsertId() (int64, error) { return 0, nil }

type updateOp struct {
	persistence.PersistenceOp
	query string
	args  []any
}

func (p *updateOp) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	p.query = query
	p.args = args
	return updateResult(1), nil
}

func TestUpdaterDoesNotGenerateDanglingAnd(t *testing.T) {
	u := &updater{tableName: "models", idColumns: []string{"id"}}
	query, err := u.buildQuery([]string{"name = :name"})
	if err != nil || query != "UPDATE models SET name = :name WHERE id = :id" {
		t.Fatalf("invalid update SQL: %q, %v", query, err)
	}
	if _, err := (&updater{tableName: "models"}).buildQuery([]string{"name = :name"}); err == nil {
		t.Fatal("accepted unbounded update")
	}
}

func TestTenantUpdaterUsesCallerScopeNotEntityTenant(t *testing.T) {
	logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
	op := &updateOp{}
	ctx := persistence.SaveToContext(context.Background(), op)
	entity := &struct {
		ID       string `db:"id"`
		Name     string `db:"name"`
		TenantID string `db:"tenant_id"`
	}{ID: "resource", Name: "new name", TenantID: "foreign-tenant"}
	u := NewTenantScopedUpdater("models", []string{"name"}, "tenant_id", []string{"id"})
	if err := u.UpdateSingle(ctx, resource.DataModel, "selected-tenant", entity); err != nil {
		t.Fatal(err)
	}
	if op.query != "UPDATE models SET name = $1 WHERE id = $2 AND tenant_id = $3" || len(op.args) != 3 || op.args[2] != "selected-tenant" {
		t.Fatalf("scope not bound independently: %s %+v", op.query, op.args)
	}
}
