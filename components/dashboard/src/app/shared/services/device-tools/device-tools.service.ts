import { Injectable } from '@angular/core';
import { map } from 'rxjs';
import {
    DeviceSimulatorsGQL, CreateDeviceSimulatorGQL, UpdateDeviceSimulatorGQL,
    DeleteDeviceSimulatorGQL, SetDeviceSimulatorStateGQL, DeviceSimulatorInput, SimulatorState,
    DiscoveredDevicesGQL, ReportDiscoveredDevicesGQL, RemoveDiscoveredDeviceGQL, DiscoveredDeviceInput,
} from '../../graphql/generated';

@Injectable({ providedIn: 'root' })
export class DeviceToolsService {
    constructor(private listQuery: DeviceSimulatorsGQL, private createMutation: CreateDeviceSimulatorGQL,
        private updateMutation: UpdateDeviceSimulatorGQL, private deleteMutation: DeleteDeviceSimulatorGQL,
        private stateMutation: SetDeviceSimulatorStateGQL, private discoveryQuery: DiscoveredDevicesGQL,
        private reportMutation: ReportDiscoveredDevicesGQL, private removeMutation: RemoveDiscoveredDeviceGQL) {}
    simulators() { return this.listQuery.fetch({ fetchPolicy: 'network-only' }).pipe(map(r => r.data.deviceSimulators)); }
    saveSimulator(id: string | null, input: DeviceSimulatorInput) {
        return id ? this.updateMutation.mutate({ variables: { id, input } }).pipe(map(r => r.data?.updateDeviceSimulator))
            : this.createMutation.mutate({ variables: { input } }).pipe(map(r => r.data?.createDeviceSimulator));
    }
    deleteSimulator(id: string) { return this.deleteMutation.mutate({ variables: { id } }); }
    setState(id: string, state: SimulatorState) { return this.stateMutation.mutate({ variables: { id, state } }).pipe(map(r => r.data?.setDeviceSimulatorState)); }
    candidates() { return this.discoveryQuery.fetch({ fetchPolicy: 'network-only' }).pipe(map(r => r.data.discoveredDevices)); }
    report(input: DiscoveredDeviceInput) { return this.reportMutation.mutate({ variables: { inputs: [input] } }); }
    removeCandidate(id: string) { return this.removeMutation.mutate({ variables: { id } }); }
}
