package device

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/stretchr/testify/require"
)

const statusTestTenant = "11111111-1111-4111-8111-111111111111"
const statusTestDevice = "22222222-2222-4222-8222-222222222222"

func TestMain(m *testing.M) {
	logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
	os.Exit(m.Run())
}

type operationRepository struct {
	DeviceRepository
	current     model.Device
	fullUpdates int
}

func (r *operationRepository) Get(_ context.Context, id, tnt string) (*model.Device, error) {
	if r.current.ID != id || r.current.TenantID != tnt {
		return nil, errors.New("device not found")
	}
	item := r.current
	return &item, nil
}

func (r *operationRepository) Update(_ context.Context, item model.Device) error {
	r.fullUpdates++
	r.current = item
	return nil
}

type statusOperationRepository struct {
	*operationRepository
	statusUpdates int
	statusErr     error
}

func (r *statusOperationRepository) UpdateStatus(ctx context.Context, id string, status model.DeviceStatus) error {
	if r.statusErr != nil {
		return r.statusErr
	}
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return err
	}
	if r.current.ID != id || r.current.TenantID != tnt {
		return errors.New("device not found")
	}
	r.statusUpdates++
	r.current.Status = status
	now := time.Now()
	r.current.UpdatedAt = &now
	return nil
}

type operationHandlerFunc func(context.Context, string, model.OperationType) (bool, error)

func (f operationHandlerFunc) HandleDeviceOperation(ctx context.Context, id string, op model.OperationType) (bool, error) {
	return f(ctx, id, op)
}

func TestSimulatedOperationPreservesConcurrentCredentialChanges(t *testing.T) {
	for _, op := range []model.OperationType{model.OperationTypeTurnOn, model.OperationTypeTurnOff} {
		t.Run(string(op), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ctx = tenant.SaveToContext(ctx, statusTestTenant)
			oldToken, newToken := "synthetic-old-token", "synthetic-new-token"
			cert, key, serial := "synthetic-cert", "synthetic-key", "synthetic-serial"
			oldTime := time.Now().Add(-time.Hour)
			r := &statusOperationRepository{operationRepository: &operationRepository{current: model.Device{
				ID: statusTestDevice, TenantID: statusTestTenant, Name: "original name", Status: model.DeviceStatusUnreachable,
				CommunicationToken: &oldToken, ClientCert: &cert, ClientCertKey: &key, ClientCertSerial: &serial,
				ClientCertExpiresAt: &oldTime, UpdatedAt: &oldTime,
				Auth: &model.Auth{CredentialForDevice: model.CredentialData{BearerToken: &model.TokenCredentialData{Token: "synthetic-old-bearer"}}},
			}}}
			s := NewService(r, nil, nil, nil)
			lookedUp, changed := make(chan struct{}), make(chan struct{})
			s.SetOperationHandler(operationHandlerFunc(func(ctx context.Context, _ string, _ model.OperationType) (bool, error) {
				// SendOperation has fetched its snapshot but has not persisted status.
				close(lookedUp)
				select {
				case <-changed:
					return true, nil
				case <-ctx.Done():
					return false, ctx.Err()
				}
			}))
			result := make(chan error, 1)
			go func() { result <- s.SendOperation(ctx, statusTestDevice, op) }()
			select {
			case <-lookedUp:
			case <-ctx.Done():
				t.Fatal("command did not reach operation handler")
			}
			// Model a completed concurrent token rotation, certificate revocation,
			// and configuration change. Channels make this interleaving race-free.
			r.current.CommunicationToken = &newToken
			r.current.ClientCert, r.current.ClientCertKey = nil, nil
			r.current.ClientCertSerial, r.current.ClientCertExpiresAt = nil, nil
			r.current.Name = "concurrently updated name"
			r.current.Auth = &model.Auth{CredentialForDevice: model.CredentialData{BearerToken: &model.TokenCredentialData{Token: "synthetic-new-bearer"}}}
			close(changed)
			select {
			case err := <-result:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal("command did not finish")
			}
			require.Equal(t, newToken, *r.current.CommunicationToken)
			require.Nil(t, r.current.ClientCert)
			require.Nil(t, r.current.ClientCertKey)
			require.Nil(t, r.current.ClientCertSerial)
			require.Nil(t, r.current.ClientCertExpiresAt)
			require.Equal(t, "synthetic-new-bearer", r.current.Auth.CredentialForDevice.BearerToken.Token)
			require.Equal(t, "concurrently updated name", r.current.Name)
			require.Equal(t, model.DeviceStatusACTIVE, r.current.Status)
			require.True(t, r.current.UpdatedAt.After(oldTime))
			require.Equal(t, 1, r.statusUpdates)
			require.Zero(t, r.fullUpdates)
		})
	}
}

func TestSimulatedOperationRequiresStatusOnlyRepository(t *testing.T) {
	r := &operationRepository{current: model.Device{ID: statusTestDevice, TenantID: statusTestTenant}}
	s := NewService(r, nil, nil, nil)
	s.SetOperationHandler(operationHandlerFunc(func(context.Context, string, model.OperationType) (bool, error) { return true, nil }))
	ctx := tenant.SaveToContext(context.Background(), statusTestTenant)
	require.ErrorContains(t, s.SendOperation(ctx, statusTestDevice, model.OperationTypeTurnOn), "status-only")
	require.Zero(t, r.fullUpdates, "legacy repositories must not fall back to full-snapshot persistence")
}

func TestSimulatedOperationReturnsStatusPersistenceError(t *testing.T) {
	failure := errors.New("status persistence failed")
	r := &statusOperationRepository{
		operationRepository: &operationRepository{current: model.Device{ID: statusTestDevice, TenantID: statusTestTenant}},
		statusErr:           failure,
	}
	s := NewService(r, nil, nil, nil)
	s.SetOperationHandler(operationHandlerFunc(func(context.Context, string, model.OperationType) (bool, error) { return true, nil }))
	ctx := tenant.SaveToContext(context.Background(), statusTestTenant)
	require.ErrorIs(t, s.SendOperation(ctx, statusTestDevice, model.OperationTypeTurnOn), failure)
	require.Zero(t, r.fullUpdates)
}
