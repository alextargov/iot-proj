package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/gorilla/mux"
)

func TestMain(m *testing.M) {
	logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
	os.Exit(m.Run())
}

type testTx struct {
	persistence.PersistenceOp
	committed bool
}

func (t *testTx) Commit() error   { t.committed = true; return nil }
func (t *testTx) Rollback() error { return nil }

type testDB struct {
	persistence.Transactioner
	tx *testTx
}

func (d *testDB) Begin() (persistence.PersistenceTx, error) { d.tx = &testTx{}; return d.tx, nil }
func (d *testDB) RollbackUnlessCommitted(_ context.Context, tx persistence.PersistenceTx) bool {
	if !d.tx.committed {
		_ = tx.Rollback()
		return true
	}
	return false
}

type testUsers struct {
	UserService
	user *model.User
}

func (s *testUsers) GetByUsername(context.Context, string) (*model.User, error) { return s.user, nil }

type testJWT struct{ JWTService }

func (s *testJWT) ValidateToken(token string) (*auth.JwtClaim, error) {
	if token != "user-jwt" {
		return nil, errors.New("invalid")
	}
	return &auth.JwtClaim{Username: "operator"}, nil
}

type testDevices struct{ device *model.Device }

func (s *testDevices) GetByToken(_ context.Context, token string) (*model.Device, error) {
	if token != "device-token" {
		return nil, errors.New("not found")
	}
	return s.device, nil
}
func (s *testDevices) GetByID(ctx context.Context, id string) (*model.Device, error) {
	tnt, _ := tenant.LoadFromContext(ctx)
	if tnt != s.device.TenantID || id != s.device.ID {
		return nil, errors.New("not found")
	}
	return s.device, nil
}

type testMetrics struct {
	count  int
	tenant string
}

func (s *testMetrics) RecordMetricWithTenant(_ context.Context, input model.DeviceMetricInput, tenantID string) (*model.DeviceMetric, error) {
	s.count++
	s.tenant = tenantID
	return &model.DeviceMetric{DeviceID: input.DeviceID}, nil
}

func metricsFixture(role model.Role) (*MetricsHandler, *testMetrics) {
	m := &testMetrics{}
	h := NewMetricsHandler(&testDB{}, m, &testDevices{device: &model.Device{ID: "device", TenantID: "personal"}}, &testUsers{user: &model.User{ID: "personal", Username: "operator", Role: role}}, &testJWT{})
	return h, m
}

func metricRequest(header string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/devices/device/metrics", strings.NewReader(`[{"metricName":"temperature","metricValue":25}]`))
	r.Header.Set("Authorization", header)
	return mux.SetURLVars(r, map[string]string{"deviceId": "device"})
}

func TestMetricsRequireAuthenticationAndOperator(t *testing.T) {
	for _, header := range []string{"", "Bearer invalid", "Bearer user-jwt"} {
		h, metrics := metricsFixture(model.RoleViewer)
		w := httptest.NewRecorder()
		h.RecordDeviceMetrics(w, metricRequest(header))
		if w.Code != http.StatusForbidden || metrics.count != 0 {
			t.Fatalf("unauthorized write for %q: %d", header, w.Code)
		}
	}
}

func TestMetricWritesUseWorkspaceRoleNotGlobalRole(t *testing.T) {
	h, metrics := metricsFixture(model.RoleAdmin)
	h.SetWorkspaceResolver(func(context.Context, *model.User, string) (string, model.Role, error) {
		return "shared", model.RoleViewer, nil
	})
	r := metricRequest("Bearer user-jwt")
	r.Header.Set("X-Workspace-ID", "shared")
	w := httptest.NewRecorder()
	h.RecordDeviceMetrics(w, r)
	if w.Code != http.StatusForbidden || metrics.count != 0 {
		t.Fatal("global admin bypassed workspace VIEWER role")
	}
}

func TestMetricDeviceTokenStillWorks(t *testing.T) {
	h, metrics := metricsFixture(model.RoleViewer)
	w := httptest.NewRecorder()
	h.RecordDeviceMetrics(w, metricRequest("Device device-token"))
	if w.Code != http.StatusCreated || metrics.count != 1 || metrics.tenant != "personal" {
		t.Fatalf("device token no longer works: %d", w.Code)
	}
}

func TestMetricWorkspaceOperatorCanRecordSharedDevice(t *testing.T) {
	h, metrics := metricsFixture(model.RoleViewer)
	h.deviceSvc = &testDevices{device: &model.Device{ID: "device", TenantID: "shared"}}
	h.SetWorkspaceResolver(func(context.Context, *model.User, string) (string, model.Role, error) {
		return "shared", model.RoleOperator, nil
	})
	w := httptest.NewRecorder()
	h.RecordDeviceMetrics(w, metricRequest("Bearer user-jwt"))
	if w.Code != http.StatusCreated || metrics.count != 1 || metrics.tenant != "shared" {
		t.Fatalf("workspace operator denied: %d", w.Code)
	}
}

func TestBatchMetricsCannotUseOneDeviceTokenForAnotherDevice(t *testing.T) {
	h, metrics := metricsFixture(model.RoleViewer)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/metrics", strings.NewReader(`{"metrics":[{"deviceId":"another-device","metricName":"temperature","metricValue":25}]}`))
	r.Header.Set("Authorization", "Device device-token")
	w := httptest.NewRecorder()
	h.RecordMetrics(w, r)
	if w.Code != http.StatusForbidden || metrics.count != 0 {
		t.Fatal("device token wrote another device's metrics")
	}
}

func TestMetricsRejectMalformedTimestampAndEmptyBatch(t *testing.T) {
	for _, body := range []string{`[]`, `[{"metricName":"temperature","metricValue":25,"recordedAt":"invalid"}]`} {
		h, metrics := metricsFixture(model.RoleOperator)
		r := httptest.NewRequest(http.MethodPost, "/api/v1/devices/device/metrics", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer user-jwt")
		r = mux.SetURLVars(r, map[string]string{"deviceId": "device"})
		w := httptest.NewRecorder()
		h.RecordDeviceMetrics(w, r)
		if w.Code != http.StatusBadRequest || metrics.count != 0 {
			t.Fatalf("invalid metrics accepted: %d", w.Code)
		}
	}
}
