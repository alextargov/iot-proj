import { Component, Inject, OnDestroy, OnInit } from '@angular/core';
import { MAT_DIALOG_DATA, MatDialog, MatDialogRef } from '@angular/material/dialog';
import { FormBuilder, Validators } from '@angular/forms';
import { forkJoin, Subscription } from 'rxjs';
import { DeviceInfoFragment, DeviceSimulatorInput, SimulatorInfoFragment, SimulatorPattern, SimulatorState } from '../../../shared/graphql/generated';
import { DeviceToolsService } from '../../../shared/services/device-tools/device-tools.service';
import { DeviceService } from '../../../shared/services/device/device.service';
import { AuthService } from '../../../shared/services/auth/auth.service';
import { I18nService } from '../../../shared/i18n/i18n.service';
import { ConfirmDialogService } from '../../../shared/components/confirm-dialog/confirm-dialog.service';

@Component({ standalone: false, selector: 'app-simulators', templateUrl: './simulators.component.html' })
export class SimulatorsComponent implements OnInit, OnDestroy {
    simulators: SimulatorInfoFragment[] = [];
    devices: DeviceInfoFragment[] = [];
    loading = false;
    error = false;
    mutationError = false;
    busy = new Set<string>();
    readonly states = SimulatorState;
    private subscriptions = new Subscription();
    private request?: Subscription;
    constructor(private tools: DeviceToolsService, private deviceService: DeviceService, private auth: AuthService,
        private dialog: MatDialog, private confirm: ConfirmDialogService, public i18n: I18nService) {}
    get canWrite(): boolean { return this.auth.hasRole('OPERATOR'); }
    ngOnInit(): void { this.refresh(); }
    ngOnDestroy(): void { this.request?.unsubscribe(); this.subscriptions.unsubscribe(); }
    deviceName(id: string): string { return this.devices.find(d => d.id === id)?.name ?? id; }
    refresh(): void {
        this.request?.unsubscribe(); this.loading = true; this.error = false;
        this.request = forkJoin({ simulators: this.tools.simulators(), devices: this.deviceService.getAllDevices() }).subscribe({
            next: data => { this.simulators = data.simulators; this.devices = data.devices; this.loading = false; },
            error: () => { this.error = true; this.loading = false; },
        });
    }
    configure(simulator?: SimulatorInfoFragment): void {
        if (!this.canWrite) return;
        const ref = this.dialog.open(SimulatorDialogComponent, { width: '720px', maxWidth: '95vw', autoFocus: 'first-tabbable', ariaLabel: this.i18n.translate(simulator ? 'Edit simulator' : 'Configure simulator'), data: { simulator, devices: this.devices } });
        this.subscriptions.add(ref.afterClosed().subscribe(saved => { if (saved) this.refresh(); }));
    }
    setState(simulator: SimulatorInfoFragment, state: SimulatorState): void {
        if (!this.canWrite || this.busy.has(simulator.id)) return;
        this.busy.add(simulator.id); this.mutationError = false;
        this.subscriptions.add(this.tools.setState(simulator.id, state).subscribe({
            next: updated => { if (updated) this.simulators = this.simulators.map(s => s.id === updated.id ? updated : s); this.busy.delete(simulator.id); },
            error: () => { this.mutationError = true; this.busy.delete(simulator.id); },
        }));
    }
    remove(simulator: SimulatorInfoFragment): void {
        if (!this.canWrite || this.busy.has(simulator.id)) return;
        this.subscriptions.add(this.confirm.confirmDelete(simulator.name, { title: this.i18n.translate('Delete simulator?') }).subscribe(yes => {
            if (!yes) return;
            this.busy.add(simulator.id); this.mutationError = false;
            this.subscriptions.add(this.tools.deleteSimulator(simulator.id).subscribe({
                next: () => { this.busy.delete(simulator.id); this.refresh(); },
                error: () => { this.busy.delete(simulator.id); this.mutationError = true; },
            }));
        }));
    }
}

@Component({ standalone: false, selector: 'app-simulator-dialog', templateUrl: './simulator-dialog.component.html' })
export class SimulatorDialogComponent implements OnDestroy {
    readonly patterns = Object.values(SimulatorPattern);
    saving = false;
    error = false;
    readonly form;
    private request?: Subscription;
    constructor(fb: FormBuilder, private tools: DeviceToolsService,
        private ref: MatDialogRef<SimulatorDialogComponent>,
        @Inject(MAT_DIALOG_DATA) public data: { simulator?: SimulatorInfoFragment; devices: DeviceInfoFragment[] }) {
        const s = data.simulator;
        this.form = fb.nonNullable.group({
            deviceId: [s?.deviceId ?? '', Validators.required], name: [s?.name ?? '', [Validators.required, Validators.maxLength(128)]],
            metricName: [s?.metricName ?? 'temperature', [Validators.required, Validators.maxLength(128)]], unit: [s?.unit ?? '', Validators.maxLength(32)],
            pattern: [s?.pattern ?? SimulatorPattern.Constant, Validators.required],
            minValue: [s?.minValue ?? 20, [Validators.required, Validators.min(-1e12), Validators.max(1e12)]], maxValue: [s?.maxValue ?? 30, [Validators.required, Validators.min(-1e12), Validators.max(1e12)]],
            intervalSeconds: [s?.intervalSeconds ?? 5, [Validators.required, Validators.min(1), Validators.max(3600), Validators.pattern(/^\d+$/)]],
            periodSeconds: [s?.periodSeconds ?? 60, [Validators.required, Validators.min(2), Validators.max(86400), Validators.pattern(/^\d+$/)]],
            simulateOperations: [s?.simulateOperations ?? true],
        });
    }
    get invalidRange(): boolean { const v = this.form.getRawValue(); return !Number.isFinite(v.minValue) || !Number.isFinite(v.maxValue) || v.minValue > v.maxValue; }
    ngOnDestroy(): void { this.request?.unsubscribe(); }
    save(): void {
        if (this.saving || this.form.invalid || this.invalidRange) { this.form.markAllAsTouched(); return; }
        this.saving = true; this.error = false;
        const raw = this.form.getRawValue();
        const input: DeviceSimulatorInput = { ...raw, name: raw.name.trim(), metricName: raw.metricName.trim(), unit: raw.unit.trim() || null };
        if (!input.name || !input.metricName) { this.saving = false; this.error = true; return; }
        this.request = this.tools.saveSimulator(this.data.simulator?.id ?? null, input).subscribe({
            next: result => { this.saving = false; if (result) this.ref.close(true); else this.error = true; },
            error: () => { this.error = true; this.saving = false; },
        });
    }
}
