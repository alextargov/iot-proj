import { DiscoveryComponent, discoveryDeviceUrl } from './discovery.component';
import { TestBed } from '@angular/core/testing';
import { CommonModule } from '@angular/common';
import { ReactiveFormsModule } from '@angular/forms';
import { provideRouter } from '@angular/router';
import { of } from 'rxjs';
import { MaterialModule } from '../../../shared/material.module';
import { I18nModule } from '../../../shared/i18n/i18n.module';
import { AuthService } from '../../../shared/services/auth/auth.service';
import { DeviceToolsService } from '../../../shared/services/device-tools/device-tools.service';

describe('discovery device URL prefill', () => {
    it('prefills a host but does not use an untrusted description path', () => {
        expect(discoveryDeviceUrl('192.168.1.10:8080')).toBe('http://192.168.1.10:8080');
        expect(discoveryDeviceUrl('https://device.example/description.xml')).toBe('https://device.example');
    });
    it('rejects credentials and executable protocols', () => {
        expect(discoveryDeviceUrl('https://secret:password@device.example')).toBe('');
        expect(discoveryDeviceUrl('file:///etc/passwd')).toBe('');
        expect(discoveryDeviceUrl('javascript://alert(1)')).toBe('');
        expect(discoveryDeviceUrl('not a valid address')).toBe('');
    });
});

describe('DiscoveryComponent template', () => {
    it('compiles and opens the report form for an operator', async () => {
        await TestBed.configureTestingModule({
            declarations: [DiscoveryComponent], imports: [CommonModule, ReactiveFormsModule, MaterialModule, I18nModule],
            providers: [provideRouter([]),
                { provide: AuthService, useValue: { hasRole: () => true } },
                { provide: DeviceToolsService, useValue: { candidates: () => of([]) } },
            ],
        }).compileComponents();
        const fixture = TestBed.createComponent(DiscoveryComponent); fixture.detectChanges();
        fixture.nativeElement.querySelector('button[aria-controls="candidate-report"]').click();
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('#candidate-report form')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('input[formControlName="fingerprint"]')).not.toBeNull();
    });
});
