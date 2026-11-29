package domain

import (
	"context"
	"fmt"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/devicetools"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
)

// StartDeviceTools launches the persisted simulator worker on the application's
// shutdown context. Root construction must initialize deviceTools first.
func (r *RootResolver) StartDeviceTools(ctx context.Context) {
	if r.deviceTools != nil {
		r.deviceTools.Start(ctx)
	}
}

func simulatorGraphQL(s *devicetools.Simulator) *graphql.DeviceSimulator {
	return &graphql.DeviceSimulator{ID: s.ID, DeviceID: s.DeviceID, Name: s.Name, MetricName: s.MetricName, Unit: s.Unit,
		Pattern: graphql.SimulatorPattern(s.Pattern), MinValue: s.MinValue, MaxValue: s.MaxValue, IntervalSeconds: s.IntervalSeconds,
		PeriodSeconds: s.PeriodSeconds, SimulateOperations: s.SimulateOperations, State: graphql.SimulatorState(s.State),
		SampleCount: s.SampleCount, LastRunAt: graphql.TimePtrToTimestampPtr(s.LastRunAt), LastError: s.LastError,
		CreatedAt: graphql.Timestamp(s.CreatedAt), UpdatedAt: graphql.Timestamp(s.UpdatedAt)}
}

func simulatorInput(input graphql.DeviceSimulatorInput) devicetools.SimulatorInput {
	return devicetools.SimulatorInput{DeviceID: input.DeviceID, Name: input.Name, MetricName: input.MetricName, Unit: input.Unit,
		Pattern: string(input.Pattern), MinValue: input.MinValue, MaxValue: input.MaxValue, IntervalSeconds: input.IntervalSeconds,
		PeriodSeconds: input.PeriodSeconds, SimulateOperations: input.SimulateOperations}
}

func discoveryGraphQL(d *devicetools.Discovery) *graphql.DiscoveredDevice {
	return &graphql.DiscoveredDevice{ID: d.ID, Fingerprint: d.Fingerprint, Name: d.Name, Protocol: graphql.DiscoveryProtocol(d.Protocol),
		Address: d.Address, ServiceType: d.ServiceType, Location: d.Location, Server: d.Server,
		LastSeenAt: graphql.Timestamp(d.LastSeenAt), ExpiresAt: graphql.Timestamp(d.ExpiresAt)}
}

func (r *RootResolver) deviceToolsTransaction(ctx context.Context, write bool, work func(context.Context) error) error {
	if err := devicetools.Authorize(ctx, write); err != nil {
		return err
	}
	if r.deviceTools == nil {
		return fmt.Errorf("device tools service is unavailable")
	}
	return r.deviceTools.InTransaction(ctx, work)
}

func (r *queryResolver) DeviceSimulators(ctx context.Context) ([]*graphql.DeviceSimulator, error) {
	result := make([]*graphql.DeviceSimulator, 0)
	err := r.deviceToolsTransaction(ctx, false, func(txCtx context.Context) error {
		items, err := r.deviceTools.ListSimulators(txCtx)
		if err != nil {
			return err
		}
		for _, item := range items {
			result = append(result, simulatorGraphQL(item))
		}
		return nil
	})
	return result, err
}

func (r *queryResolver) DiscoveredDevices(ctx context.Context) ([]*graphql.DiscoveredDevice, error) {
	result := make([]*graphql.DiscoveredDevice, 0)
	err := r.deviceToolsTransaction(ctx, false, func(txCtx context.Context) error {
		items, err := r.deviceTools.ListDiscoveries(txCtx)
		if err != nil {
			return err
		}
		for _, item := range items {
			result = append(result, discoveryGraphQL(item))
		}
		return nil
	})
	return result, err
}

func (r *mutationResolver) CreateDeviceSimulator(ctx context.Context, input graphql.DeviceSimulatorInput) (*graphql.DeviceSimulator, error) {
	var result *graphql.DeviceSimulator
	err := r.deviceToolsTransaction(ctx, true, func(txCtx context.Context) error {
		item, err := r.deviceTools.CreateSimulator(txCtx, simulatorInput(input))
		if err != nil {
			return err
		}
		result = simulatorGraphQL(item)
		return nil
	})
	return result, err
}

func (r *mutationResolver) UpdateDeviceSimulator(ctx context.Context, id string, input graphql.DeviceSimulatorInput) (*graphql.DeviceSimulator, error) {
	var result *graphql.DeviceSimulator
	err := r.deviceToolsTransaction(ctx, true, func(txCtx context.Context) error {
		item, err := r.deviceTools.UpdateSimulator(txCtx, id, simulatorInput(input))
		if err != nil {
			return err
		}
		result = simulatorGraphQL(item)
		return nil
	})
	return result, err
}

func (r *mutationResolver) SetDeviceSimulatorState(ctx context.Context, id string, state graphql.SimulatorState) (*graphql.DeviceSimulator, error) {
	var result *graphql.DeviceSimulator
	err := r.deviceToolsTransaction(ctx, true, func(txCtx context.Context) error {
		item, err := r.deviceTools.SetSimulatorState(txCtx, id, string(state))
		if err != nil {
			return err
		}
		result = simulatorGraphQL(item)
		return nil
	})
	return result, err
}

func (r *mutationResolver) DeleteDeviceSimulator(ctx context.Context, id string) (string, error) {
	err := r.deviceToolsTransaction(ctx, true, func(txCtx context.Context) error { return r.deviceTools.DeleteSimulator(txCtx, id) })
	return id, err
}

func (r *mutationResolver) ReportDiscoveredDevices(ctx context.Context, inputs []*graphql.DiscoveredDeviceInput) ([]*graphql.DiscoveredDevice, error) {
	result := make([]*graphql.DiscoveredDevice, 0)
	err := r.deviceToolsTransaction(ctx, true, func(txCtx context.Context) error {
		if len(inputs) > devicetools.MaxDiscoveryBatch {
			return fmt.Errorf("too many discovery candidates")
		}
		converted := make([]devicetools.DiscoveryInput, 0, len(inputs))
		for _, input := range inputs {
			if input == nil {
				return fmt.Errorf("discovery input must not be null")
			}
			converted = append(converted, devicetools.DiscoveryInput{Fingerprint: input.Fingerprint, Name: input.Name,
				Protocol: string(input.Protocol), Address: input.Address, ServiceType: input.ServiceType, Location: input.Location,
				Server: input.Server, TTLSeconds: input.TTLSeconds})
		}
		items, err := r.deviceTools.ReportDiscoveries(txCtx, converted)
		if err != nil {
			return err
		}
		for _, item := range items {
			result = append(result, discoveryGraphQL(item))
		}
		return nil
	})
	return result, err
}

func (r *mutationResolver) RemoveDiscoveredDevice(ctx context.Context, id string) (string, error) {
	err := r.deviceToolsTransaction(ctx, true, func(txCtx context.Context) error { return r.deviceTools.DeleteDiscovery(txCtx, id) })
	return id, err
}
