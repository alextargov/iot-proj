import { Component, OnDestroy, OnInit } from '@angular/core';
import { FormBuilder, Validators } from '@angular/forms';
import { Router } from '@angular/router';
import { Subscription } from 'rxjs';
import { DiscoveryInfoFragment, DiscoveryProtocol, DiscoveredDeviceInput } from '../../../shared/graphql/generated';
import { DeviceToolsService } from '../../../shared/services/device-tools/device-tools.service';
import { AuthService } from '../../../shared/services/auth/auth.service';
import { I18nService } from '../../../shared/i18n/i18n.service';

/** Only prefill HTTP(S) hosts. Discovered URLs are never automatically opened or fetched. */
export function discoveryDeviceUrl(address: string): string {
    // Browser URL implementations can encode spaces in an invalid hostname
    // instead of rejecting it. Reject ambiguous input before normalizing.
    if (!address || /[\s\\]/.test(address)) return '';
    try {
        const url = new URL(address.includes('://') ? address : `http://${address}`);
        return ['http:', 'https:'].includes(url.protocol) && !!url.hostname && !url.hostname.includes('%') && !url.username && !url.password ? url.origin : '';
    } catch { return ''; }
}

@Component({ standalone: false, selector: 'app-discovery', templateUrl: './discovery.component.html' })
export class DiscoveryComponent implements OnInit, OnDestroy {
    candidates: DiscoveryInfoFragment[] = [];
    loading = false;
    error = false;
    saving = false;
    mutationError = false;
    showReport = false;
    busy = new Set<string>();
    readonly form;
    private subscriptions = new Subscription();
    private request?: Subscription;

    constructor(fb: FormBuilder, private tools: DeviceToolsService, private auth: AuthService,
        private router: Router, public i18n: I18nService) {
        this.form = fb.nonNullable.group({
            fingerprint: ['', [Validators.required, Validators.maxLength(512)]], name: ['', [Validators.required, Validators.maxLength(256)]],
            address: ['', [Validators.required, Validators.maxLength(2048)]], serviceType: ['', [Validators.required, Validators.maxLength(512)]],
            location: [''], server: [''], ttlSeconds: [300, [Validators.required, Validators.min(1), Validators.max(86400), Validators.pattern(/^\d+$/)]],
        });
    }
    get canWrite(): boolean { return this.auth.hasRole('OPERATOR'); }
    ngOnInit(): void { this.refresh(); }
    ngOnDestroy(): void { this.request?.unsubscribe(); this.subscriptions.unsubscribe(); }
    refresh(): void {
        this.request?.unsubscribe(); this.loading = true; this.error = false;
        this.request = this.tools.candidates().subscribe({
            next: rows => { this.candidates = rows; this.loading = false; },
            error: () => { this.error = true; this.loading = false; },
        });
    }
    add(candidate: DiscoveryInfoFragment): void {
        if (!this.canWrite) return;
        this.router.navigate(['/devices/create'], { state: { discovery: {
            name: candidate.name,
            description: `${candidate.serviceType} (${candidate.protocol})${candidate.location ? ` · ${candidate.location}` : ''}`,
            deviceURL: discoveryDeviceUrl(candidate.location ?? '') || discoveryDeviceUrl(candidate.address),
        } } });
    }
    report(): void {
        if (!this.canWrite || this.saving || this.form.invalid) return;
        const value = this.form.getRawValue();
        const input: DiscoveredDeviceInput = { ...value, protocol: DiscoveryProtocol.Ssdp, fingerprint: value.fingerprint.trim(), name: value.name.trim(), address: value.address.trim(), serviceType: value.serviceType.trim(), location: value.location.trim() || null, server: value.server.trim() || null };
        if (!input.fingerprint || !input.name || !input.address || !input.serviceType) { this.mutationError = true; return; }
        this.saving = true; this.mutationError = false;
        this.subscriptions.add(this.tools.report(input).subscribe({
            next: () => { this.saving = false; this.showReport = false; this.form.reset(); this.refresh(); },
            error: () => { this.saving = false; this.mutationError = true; },
        }));
    }
    remove(candidate: DiscoveryInfoFragment): void {
        if (!this.canWrite || this.busy.has(candidate.id)) return;
        this.busy.add(candidate.id); this.mutationError = false;
        this.subscriptions.add(this.tools.removeCandidate(candidate.id).subscribe({
            next: () => { this.busy.delete(candidate.id); this.candidates = this.candidates.filter(c => c.id !== candidate.id); },
            error: () => { this.busy.delete(candidate.id); this.mutationError = true; },
        }));
    }
}
