package devicetools

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
)

type DeviceReader interface {
	GetByID(context.Context, string) (*model.Device, error)
}

// RecordMetric (not RecordMetrics or RecordMetricWithTenant) invokes the shared
// metric service's alert evaluator, rule evaluator and subscription publisher.
type MetricRecorder interface {
	RecordMetric(context.Context, model.DeviceMetricInput) (*model.DeviceMetric, error)
}

// OperationHandler can be installed on the existing device service. Call after
// tenant-scoped device lookup, before looking up a host or issuing HTTP.
// handled=true means the command was simulated; do not contact hardware.
type OperationHandler interface {
	HandleDeviceOperation(context.Context, string, model.OperationType) (handled bool, err error)
}

type Service struct {
	transactions persistence.Transactioner
	store        Store
	devices      DeviceReader
	metrics      MetricRecorder
	now          func() time.Time
	start        sync.Once
}

func NewService(transactions persistence.Transactioner, store Store, devices DeviceReader, metrics MetricRecorder) *Service {
	return &Service{transactions: transactions, store: store, devices: devices, metrics: metrics, now: time.Now}
}

// InTransaction is used by GraphQL entrypoints. Other APIs use the transaction
// already present in ctx, allowing device operation/rule integration to be atomic.
func (s *Service) InTransaction(ctx context.Context, work func(context.Context) error) error {
	tx, err := persistence.BeginContext(ctx, s.transactions)
	if err != nil {
		return err
	}
	defer s.transactions.RollbackUnlessCommitted(ctx, tx)
	if err := work(persistence.SaveToContext(ctx, tx)); err != nil {
		return err
	}
	return tx.Commit()
}

func tenantID(ctx context.Context) (string, error) {
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return "", err
	}
	if err := ValidateID(tnt); err != nil {
		return "", fmt.Errorf("invalid workspace: %w", err)
	}
	return tnt, nil
}

func (s *Service) ListSimulators(ctx context.Context) ([]*Simulator, error) {
	tnt, err := tenantID(ctx)
	if err != nil {
		return nil, err
	}
	return s.store.ListSimulators(ctx, tnt)
}

func (s *Service) verifyDevice(ctx context.Context, tnt, id string) error {
	d, err := s.devices.GetByID(ctx, id)
	if err != nil {
		return ErrNotFound
	}
	if d == nil || d.TenantID != tnt {
		return ErrNotFound
	}
	return nil
}

func (s *Service) CreateSimulator(ctx context.Context, input SimulatorInput) (*Simulator, error) {
	tnt, err := tenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := input.Validate(); err != nil {
		return nil, err
	}
	if err := s.verifyDevice(ctx, tnt, input.DeviceID); err != nil {
		return nil, err
	}
	now := s.now().UTC()
	item := &Simulator{SimulatorInput: input, ID: uuid.NewString(), TenantID: tnt, State: Stopped, CreatedAt: now, UpdatedAt: now}
	if err := s.store.SaveSimulator(ctx, item, true); err != nil {
		return nil, err
	}
	return item, nil
}

func (s *Service) UpdateSimulator(ctx context.Context, id string, input SimulatorInput) (*Simulator, error) {
	tnt, err := tenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := ValidateID(id); err != nil {
		return nil, err
	}
	if err := input.Validate(); err != nil {
		return nil, err
	}
	item, err := s.store.GetSimulator(ctx, tnt, id)
	if err != nil {
		return nil, err
	}
	if err := s.verifyDevice(ctx, tnt, input.DeviceID); err != nil {
		return nil, err
	}
	item.SimulatorInput = input
	item.SampleCount, item.LastRunAt, item.LastError = 0, nil, nil
	item.UpdatedAt = s.now().UTC()
	if item.State == Running {
		next := item.UpdatedAt
		item.NextRunAt = &next
	}
	if err := s.store.SaveSimulator(ctx, item, false); err != nil {
		return nil, err
	}
	return item, nil
}

func (s *Service) DeleteSimulator(ctx context.Context, id string) error {
	tnt, err := tenantID(ctx)
	if err != nil {
		return err
	}
	if err := ValidateID(id); err != nil {
		return err
	}
	return s.store.DeleteSimulator(ctx, tnt, id)
}

func (s *Service) SetSimulatorState(ctx context.Context, id, state string) (*Simulator, error) {
	tnt, err := tenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := ValidateID(id); err != nil {
		return nil, err
	}
	if err := ValidateState(state); err != nil {
		return nil, err
	}
	item, err := s.store.GetSimulator(ctx, tnt, id)
	if err != nil {
		return nil, err
	}
	if err := s.verifyDevice(ctx, tnt, item.DeviceID); err != nil {
		return nil, err
	}
	item.State, item.NextRunAt = state, nil
	item.UpdatedAt = s.now().UTC()
	item.LastError = nil
	if state == Running {
		next := item.UpdatedAt
		item.NextRunAt = &next
	}
	if state == Stopped {
		item.SampleCount, item.LastRunAt = 0, nil
	}
	if err := s.store.SaveSimulator(ctx, item, false); err != nil {
		return nil, err
	}
	return item, nil
}

func (s *Service) HandleDeviceOperation(ctx context.Context, deviceID string, op model.OperationType) (bool, error) {
	tnt, err := tenantID(ctx)
	if err != nil {
		return false, err
	}
	if err := ValidateID(deviceID); err != nil {
		return false, err
	}
	state := Running
	switch op {
	case model.OperationTypeTurnOn:
	case model.OperationTypeTurnOff:
		state = Paused
	default:
		return false, fmt.Errorf("unsupported operation type")
	}
	if err := s.verifyDevice(ctx, tnt, deviceID); err != nil {
		return false, err
	}
	return s.store.HandleOperation(ctx, tnt, deviceID, state, s.now().UTC())
}

func (s *Service) ListDiscoveries(ctx context.Context) ([]*Discovery, error) {
	tnt, err := tenantID(ctx)
	if err != nil {
		return nil, err
	}
	return s.store.ListDiscoveries(ctx, tnt, s.now().UTC())
}

func (s *Service) ReportDiscoveries(ctx context.Context, inputs []DiscoveryInput) ([]*Discovery, error) {
	tnt, err := tenantID(ctx)
	if err != nil {
		return nil, err
	}
	if len(inputs) > MaxDiscoveryBatch {
		return nil, fmt.Errorf("at most %d discovery candidates per request", MaxDiscoveryBatch)
	}
	now := s.now().UTC()
	items := make([]*Discovery, 0, len(inputs))
	seen := make(map[string]bool, len(inputs))
	// Validate every input before touching the repository. Duplicate fingerprints
	// in a submission yield one result and cannot consume multiple quota slots.
	for _, input := range inputs {
		if err := input.Validate(); err != nil {
			return nil, err
		}
		if seen[input.Fingerprint] {
			continue
		}
		seen[input.Fingerprint] = true
		items = append(items, &Discovery{DiscoveryInput: input, ID: uuid.NewString(), TenantID: tnt, LastSeenAt: now, ExpiresAt: now.Add(time.Duration(input.TTLSeconds) * time.Second)})
	}
	if len(items) == 0 {
		return items, nil
	}
	return s.store.ReportDiscoveries(ctx, tnt, items, now)
}

func (s *Service) DeleteDiscovery(ctx context.Context, id string) error {
	tnt, err := tenantID(ctx)
	if err != nil {
		return err
	}
	if err := ValidateID(id); err != nil {
		return err
	}
	return s.store.DeleteDiscovery(ctx, tnt, id)
}

// Start launches one worker per service instance; cancellation stops it. Due
// configs are loaded from the DB on every tick, including after process restart.
func (s *Service) Start(ctx context.Context) {
	s.start.Do(func() {
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				if ctx.Err() != nil {
					return
				}
				runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				if err := s.RunOnce(runCtx, s.now().UTC()); err != nil && ctx.Err() == nil {
					logger.C(ctx).Warnf("Device simulator worker failed: %v", err)
				}
				cancel()
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	})
}

// RunOnce is deterministic given now and the stored sample count. At most 100
// samples are processed per tick, with no catch-up flood after downtime.
func (s *Service) RunOnce(ctx context.Context, now time.Time) error {
	for processed := 0; processed < MaxSimulators; processed++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		found := false
		err := s.InTransaction(ctx, func(txCtx context.Context) error {
			item, err := s.store.ClaimDue(txCtx, now)
			if err != nil || item == nil {
				return err
			}
			found = true
			if err := item.SimulatorInput.Validate(); err != nil {
				return err
			}
			if err := ValidateID(item.TenantID); err != nil {
				return err
			}
			txCtx = tenant.SaveToContext(txCtx, item.TenantID)
			if err := s.verifyDevice(txCtx, item.TenantID, item.DeviceID); err != nil {
				return err
			}
			db, err := persistence.FromCtx(txCtx)
			if err != nil {
				return err
			}
			// Recover a failed SQL statement without aborting schedule/error storage.
			if _, err := db.ExecContext(txCtx, `SAVEPOINT simulator_metric`); err != nil {
				return err
			}
			_, recordErr := s.metrics.RecordMetric(txCtx, model.DeviceMetricInput{DeviceID: item.DeviceID, MetricName: item.MetricName, MetricValue: Value(*item), Unit: item.Unit, RecordedAt: &now})
			if recordErr != nil {
				if _, err := db.ExecContext(txCtx, `ROLLBACK TO SAVEPOINT simulator_metric`); err != nil {
					return err
				}
				message := "Metric recording failed; see orchestrator logs"
				item.LastError = &message
				logger.C(ctx).Warnf("Simulator %s metric recording failed: %v", item.ID, recordErr)
			} else {
				item.LastError, item.LastRunAt = nil, &now
				// Keep GraphQL Int representable even after years of 1-second samples.
				if item.SampleCount == 2147483647 {
					item.SampleCount = 0
				} else {
					item.SampleCount++
				}
			}
			if _, err := db.ExecContext(txCtx, `RELEASE SAVEPOINT simulator_metric`); err != nil {
				return err
			}
			next := now.Add(time.Duration(item.IntervalSeconds) * time.Second)
			item.NextRunAt, item.UpdatedAt = &next, now
			return s.store.FinishSample(txCtx, item)
		})
		if err != nil {
			return err
		}
		if !found {
			return nil
		}
	}
	return nil
}
