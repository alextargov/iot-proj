import { Injectable } from '@angular/core';
import { EMPTY, expand, map, reduce } from 'rxjs';
import { DeviceGroupsGQL, DeviceGroupInfoFragment, CreateDeviceGroupGQL, UpdateDeviceGroupGQL, DeleteDeviceGroupGQL,
    AssignDevicesToGroupGQL, RemoveDevicesFromGroupGQL, DeviceGroupInput } from '../../graphql/generated';

@Injectable({ providedIn: 'root' })
export class DeviceGroupService {
    constructor(private query: DeviceGroupsGQL, private createMutation: CreateDeviceGroupGQL,
        private updateMutation: UpdateDeviceGroupGQL, private deleteMutation: DeleteDeviceGroupGQL,
        private assignMutation: AssignDevicesToGroupGQL, private removeMutation: RemoveDevicesFromGroupGQL) {}
    private page(after?: string) { return this.query.fetch({ variables: { first: 100, after }, fetchPolicy: 'network-only' }).pipe(map(r => r.data.deviceGroups)); }
    list() {
        return this.page().pipe(expand(rows => rows.length === 100 ? this.page(rows[rows.length - 1].id) : EMPTY),
            reduce((all, page) => [...all, ...page], [] as DeviceGroupInfoFragment[]));
    }
    save(id: string | null, input: DeviceGroupInput) {
        return id ? this.updateMutation.mutate({ variables: { id, input } }).pipe(map(r => r.data?.updateDeviceGroup))
            : this.createMutation.mutate({ variables: { input } }).pipe(map(r => r.data?.createDeviceGroup));
    }
    delete(id: string) { return this.deleteMutation.mutate({ variables: { id } }); }
    assign(groupId: string, deviceIds: string[]) { return this.assignMutation.mutate({ variables: { groupId, deviceIds } }).pipe(map(r => r.data?.assignDevicesToGroup)); }
    remove(groupId: string, deviceIds: string[]) { return this.removeMutation.mutate({ variables: { groupId, deviceIds } }).pipe(map(r => r.data?.removeDevicesFromGroup)); }
}
