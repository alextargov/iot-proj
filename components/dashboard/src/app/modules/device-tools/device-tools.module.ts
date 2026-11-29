import { NgModule } from '@angular/core';
import { RouterModule } from '@angular/router';
import { CoreModule } from '../../core/core.module';
import { SharedModule } from '../../shared/shared.module';
import { MaterialModule } from '../../shared/material.module';
import { SimulatorsComponent, SimulatorDialogComponent } from './simulators/simulators.component';
import { DiscoveryComponent } from './discovery/discovery.component';
import { GroupsComponent, GroupDialogComponent } from './groups/groups.component';

@NgModule({
    declarations: [SimulatorsComponent, SimulatorDialogComponent, DiscoveryComponent, GroupsComponent, GroupDialogComponent],
    imports: [CoreModule, SharedModule, MaterialModule, RouterModule.forChild([
        { path: 'simulators', component: SimulatorsComponent },
        { path: 'discovery', component: DiscoveryComponent },
        { path: 'groups', component: GroupsComponent },
    ])],
})
export class DeviceToolsModule {}
