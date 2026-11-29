package audit

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// This test only runs through scripts/test-backlog-database.sh, which supplies
// an explicitly disposable local Postgres URL. Ordinary unit tests skip it.
func TestAuditPaginationDatabase(t *testing.T) {
	url := os.Getenv("APP_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable database test script")
	}
	db, err := sqlx.Connect("postgres", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ctx := persistence.SaveToContext(context.Background(), &persistence.Transaction{Tx: tx})
	repo := NewRepository(NewConverter())
	tenantID, foreignID, actorID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	// Identical timestamps exercise the UUID tie-breaker as well as lookahead.
	stamp := time.Now().UTC()
	for i := 0; i < 5; i++ {
		if err := repo.Create(ctx, &model.AuditLog{ID: uuid.NewString(), TenantID: tenantID, UserID: actorID, Username: "fixture", Action: model.AuditActionCreate, ResourceType: "Device", Status: model.AuditStatusSuccess, CreatedAt: stamp}); err != nil {
			t.Fatal(err)
		}
	}
	foreignCursor := uuid.NewString()
	if err := repo.Create(ctx, &model.AuditLog{ID: foreignCursor, TenantID: foreignID, UserID: actorID, Username: "fixture", Action: model.AuditActionCreate, ResourceType: "Device", Status: model.AuditStatusSuccess, CreatedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	cursor := ""
	for {
		rows, count, err := repo.ListByTenant(ctx, tenantID, 2, cursor)
		if err != nil {
			t.Fatal(err)
		}
		if count != 5 {
			t.Fatalf("wrong tenant count: %d", count)
		}
		for _, row := range rows {
			if row.TenantID != tenantID || seen[row.ID] {
				t.Fatal("cross-tenant or duplicate audit row")
			}
			seen[row.ID] = true
			cursor = row.ID
		}
		if len(rows) < 2 {
			break
		}
	}
	if len(seen) != 5 {
		t.Fatalf("pagination lost rows: %d", len(seen))
	}
	rows, _, err := repo.ListByTenant(ctx, tenantID, 2, foreignCursor)
	if err != nil || len(rows) != 0 {
		t.Fatalf("foreign cursor resolved: %v, %d rows", err, len(rows))
	}
}
