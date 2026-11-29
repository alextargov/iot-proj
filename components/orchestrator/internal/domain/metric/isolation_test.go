package metric

import (
	"context"
	"os"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type fixtureUUID struct{}

func (fixtureUUID) Generate() string { return uuid.NewString() }

func TestMetricWorkspaceIsolationDatabase(t *testing.T) {
	url := os.Getenv("APP_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable database test script")
	}
	logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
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
	base := persistence.SaveToContext(context.Background(), &persistence.Transaction{Tx: tx})
	owners := []string{uuid.NewString(), uuid.NewString()}
	devices := []string{uuid.NewString(), uuid.NewString()}
	for i, owner := range owners {
		dataModel := uuid.NewString()
		if _, err := tx.Exec(`INSERT INTO users(id,username,password,role) VALUES($1,$2,'fixture','ADMIN')`, owner, "fixture-"+owner); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO data_models(id,tenant_id,name,description,schema) VALUES($1,$2,'model','fixture','{}')`, dataModel, owner); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO devices(id,tenant_id,name,status,data_model_id) VALUES($1,$2,'device','INITIAL',$3)`, devices[i], owner, dataModel); err != nil {
			t.Fatal(err)
		}
	}
	repo := NewRepository(NewConverter())
	svc := NewService(repo, fixtureUUID{})
	for i, owner := range owners {
		ctx := tenant.SaveToContext(base, owner)
		if _, err := svc.RecordMetric(ctx, model.DeviceMetricInput{DeviceID: devices[i], MetricName: "temperature", MetricValue: 25}); err != nil {
			t.Fatal(err)
		}
	}
	own := tenant.SaveToContext(base, owners[0])
	if _, err := svc.RecordMetric(own, model.DeviceMetricInput{DeviceID: devices[1], MetricName: "temperature", MetricValue: 99}); err == nil {
		t.Fatal("foreign device metric write succeeded")
	}
	if _, err := svc.GetDeviceMetrics(own, devices[1], model.MetricFilter{}); err == nil {
		t.Fatal("foreign metrics read succeeded")
	}
	if _, err := svc.GetAggregatedMetrics(own, devices[1], "SUM", model.MetricFilter{}); err == nil {
		t.Fatal("foreign aggregate read succeeded")
	}
	if err := svc.DeleteByDeviceID(own, devices[1]); err == nil {
		t.Fatal("foreign metrics delete succeeded")
	}
	rows, err := repo.GetByDeviceID(own, devices[1], model.MetricFilter{})
	if err != nil || len(rows) != 0 {
		t.Fatal("repository bypassed tenant filter")
	}
	rows, err = svc.GetDeviceMetrics(own, devices[0], model.MetricFilter{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("own metric read failed: %v", err)
	}
}
