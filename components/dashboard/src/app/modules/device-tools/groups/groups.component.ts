import { Component, Inject, OnDestroy, OnInit } from '@angular/core';
import { MAT_DIALOG_DATA, MatDialog, MatDialogRef } from '@angular/material/dialog';
import { FormBuilder, Validators } from '@angular/forms';
import { forkJoin, Subscription } from 'rxjs';
import { DeviceGroupInfoFragment, DeviceInfoFragment } from '../../../shared/graphql/generated';
import { DeviceGroupService } from '../../../shared/services/device-group/device-group.service';
import { DeviceService } from '../../../shared/services/device/device.service';
import { AuthService } from '../../../shared/services/auth/auth.service';
import { I18nService } from '../../../shared/i18n/i18n.service';
import { ConfirmDialogService } from '../../../shared/components/confirm-dialog/confirm-dialog.service';

export function descendantIds(groups: DeviceGroupInfoFragment[], id: string): Set<string> {
    const result = new Set([id]);
    let grew = true;
    while (grew) {
        grew = false;
        for (const group of groups) if (group.parentId && result.has(group.parentId) && !result.has(group.id)) { result.add(group.id); grew = true; }
    }
    return result;
}

export function groupHierarchy(groups: DeviceGroupInfoFragment[]): { group: DeviceGroupInfoFragment; depth: number }[] {
    const result: { group: DeviceGroupInfoFragment; depth: number }[] = [];
    const visited = new Set<string>();
    const walk = (group: DeviceGroupInfoFragment, depth: number) => {
        if (visited.has(group.id)) return;
        visited.add(group.id); result.push({ group, depth });
        groups.filter(g => g.parentId === group.id).forEach(g => walk(g, depth + 1));
    };
    groups.filter(g => !g.parentId || !groups.some(p => p.id === g.parentId)).forEach(g => walk(g, 0));
    groups.forEach(g => walk(g, 0)); // Defensive cycle handling for corrupt legacy data.
    return result;
}

@Component({ standalone: false, selector: 'app-device-groups', templateUrl: './groups.component.html' })
export class GroupsComponent implements OnInit, OnDestroy {
    groups: DeviceGroupInfoFragment[] = [];
    devices: DeviceInfoFragment[] = [];
    selectedId: string | null = null;
    selectedDevices: string[] = [];
    search = '';
    loading = false;
    error = false;
    busy = false;
    mutationError = false;
    private request?: Subscription;
    private subscriptions = new Subscription();
    constructor(private service: DeviceGroupService, private deviceService: DeviceService, private auth: AuthService,
        private dialog: MatDialog, private confirm: ConfirmDialogService, public i18n: I18nService) {}
    get canWrite(): boolean { return this.auth.hasRole('OPERATOR'); }
    get hierarchy() { return groupHierarchy(this.groups).filter(row => row.group.name.toLowerCase().includes(this.search.toLowerCase())); }
    get selected() { return this.groups.find(g => g.id === this.selectedId); }
    get members() { return this.devices.filter(d => this.selected?.deviceIds.includes(d.id)); }
    get availableDevices() { return this.devices.filter(d => !this.selected?.deviceIds.includes(d.id)); }
    ngOnInit(): void { this.refresh(); }
    ngOnDestroy(): void { this.request?.unsubscribe(); this.subscriptions.unsubscribe(); }
    select(id: string): void { this.selectedId = id; this.selectedDevices = []; }
    refresh(): void {
        this.request?.unsubscribe(); this.loading = true; this.error = false;
        this.request = forkJoin({ groups: this.service.list(), devices: this.deviceService.getAllDevices() }).subscribe({
            next: data => { this.groups = data.groups; this.devices = data.devices; if (!this.groups.some(g => g.id === this.selectedId)) this.selectedId = null; this.loading = false; },
            error: () => { this.error = true; this.loading = false; },
        });
    }
    configure(group?: DeviceGroupInfoFragment): void {
        if (!this.canWrite) return;
        const ref = this.dialog.open(GroupDialogComponent, { width: '560px', maxWidth: '95vw', ariaLabel: this.i18n.translate(group ? 'Edit group' : 'Create group'), data: { group, groups: this.groups } });
        this.subscriptions.add(ref.afterClosed().subscribe(saved => { if (saved) { this.selectedId = saved; this.refresh(); } }));
    }
    assign(): void {
        const group = this.selected;
        if (!this.canWrite || !group || this.busy || !this.selectedDevices.length || this.selectedDevices.length > 100) return;
        this.busy = true; this.mutationError = false;
        this.subscriptions.add(this.service.assign(group.id, this.selectedDevices).subscribe({
            next: updated => { if (updated) this.groups = this.groups.map(g => g.id === updated.id ? updated : g); this.selectedDevices = []; this.busy = false; },
            error: () => { this.mutationError = true; this.busy = false; },
        }));
    }
    removeDevice(device: DeviceInfoFragment): void {
        const group = this.selected;
        if (!this.canWrite || !group || this.busy) return;
        this.busy = true; this.mutationError = false;
        this.subscriptions.add(this.service.remove(group.id, [device.id]).subscribe({
            next: updated => { if (updated) this.groups = this.groups.map(g => g.id === updated.id ? updated : g); this.busy = false; },
            error: () => { this.mutationError = true; this.busy = false; },
        }));
    }
    deleteGroup(): void {
        const group = this.selected;
        if (!this.canWrite || !group || this.busy) return;
        this.subscriptions.add(this.confirm.confirmDelete(group.name, { title: this.i18n.translate('Delete group?'), message: this.i18n.translate('Devices are kept. Child groups become root groups.') }).subscribe(yes => {
            if (!yes) return;
            this.busy = true; this.mutationError = false;
            this.subscriptions.add(this.service.delete(group.id).subscribe({
                next: () => { this.selectedId = null; this.busy = false; this.refresh(); },
                error: () => { this.busy = false; this.mutationError = true; },
            }));
        }));
    }
}

@Component({ standalone: false, selector: 'app-group-dialog', templateUrl: './group-dialog.component.html' })
export class GroupDialogComponent implements OnDestroy {
    readonly form;
    readonly parents: DeviceGroupInfoFragment[];
    saving = false;
    error = false;
    private request?: Subscription;
    constructor(fb: FormBuilder, private service: DeviceGroupService, private ref: MatDialogRef<GroupDialogComponent>,
        @Inject(MAT_DIALOG_DATA) public data: { group?: DeviceGroupInfoFragment; groups: DeviceGroupInfoFragment[] }) {
        const excluded = data.group ? descendantIds(data.groups, data.group.id) : new Set<string>();
        this.parents = data.groups.filter(g => !excluded.has(g.id));
        this.form = fb.nonNullable.group({ name: [data.group?.name ?? '', [Validators.required, Validators.maxLength(256)]], description: [data.group?.description ?? ''], parentId: [data.group?.parentId ?? ''] });
    }
    ngOnDestroy(): void { this.request?.unsubscribe(); }
    save(): void {
        if (this.saving || this.form.invalid) return;
        const raw = this.form.getRawValue();
        if (!raw.name.trim()) { this.error = true; return; }
        this.saving = true; this.error = false;
        this.request = this.service.save(this.data.group?.id ?? null, { name: raw.name.trim(), description: raw.description.trim() || null, parentId: raw.parentId || null }).subscribe({
            next: group => { this.saving = false; if (group) this.ref.close(group.id); else this.error = true; },
            error: () => { this.saving = false; this.error = true; },
        });
    }
}
