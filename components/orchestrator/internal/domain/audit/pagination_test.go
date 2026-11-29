package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
)

type pageService struct {
	AuditService
	logs      []*model.AuditLog
	requested int
}

func (s *pageService) ListByTenant(_ context.Context, _ string, first int, _ string) ([]*model.AuditLog, int, error) {
	s.requested = first
	return s.logs, 100, nil
}

func TestAuditHasNextPageUsesLookaheadNotTotalCount(t *testing.T) {
	for _, count := range []int{0, 2, 3} {
		svc := &pageService{}
		for i := 0; i < count; i++ {
			svc.logs = append(svc.logs, &model.AuditLog{ID: "entry"})
		}
		r := NewResolver(&recorderDB{tx: &recorderTx{}}, svc, NewConverter())
		first := 2
		page, err := r.AuditLogs(tenant.SaveToContext(context.Background(), "tenant"), &first, nil)
		if err != nil {
			t.Fatal(err)
		}
		if svc.requested != 3 || page.PageInfo.HasNextPage != (count > first) || len(page.Data) > first {
			t.Fatalf("wrong pagination with %d rows: %+v", count, page)
		}
	}
}

type auditQueryOp struct {
	persistence.PersistenceOp
	query string
	args  []any
}

func (p *auditQueryOp) GetContext(_ context.Context, dest any, _ string, _ ...any) error {
	*dest.(*int) = 0
	return nil
}
func (p *auditQueryOp) SelectContext(_ context.Context, dest any, query string, args ...any) error {
	p.query, p.args = query, args
	*dest.(*EntityCollection) = EntityCollection{}
	return nil
}

func TestAuditCursorLookupIsScopedToSameTenant(t *testing.T) {
	op := &auditQueryOp{}
	ctx := persistence.SaveToContext(context.Background(), op)
	_, _, err := NewRepository(NewConverter()).ListByTenant(ctx, "own-tenant", 20, "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(op.query, "WHERE tenant_id = $1 AND id = $2") || op.args[0] != "own-tenant" {
		t.Fatalf("cursor is not tenant isolated: %s", op.query)
	}
}

func TestAuditRejectsUnboundedPageSizesAndMalformedCursor(t *testing.T) {
	r := NewRepository(NewConverter())
	for _, first := range []int{-1, 0, 202} {
		if _, _, err := r.ListByTenant(context.Background(), "tenant", first, ""); err == nil {
			t.Fatalf("accepted page size %d", first)
		}
	}
	if _, _, err := r.ListByTenant(context.Background(), "tenant", 20, "not-a-uuid"); err == nil {
		t.Fatal("accepted malformed cursor")
	}
}
