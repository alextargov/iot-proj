import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { NoopAnimationsModule } from '@angular/platform-browser/animations';
import { ActivatedRoute, convertToParamMap, Router, RouterLink } from '@angular/router';
import { RouterTestingModule } from '@angular/router/testing';
import { NEVER, of } from 'rxjs';

import { DevicesListComponent } from './devices-list.component';
import { ComponentsModule } from '../../../shared/components/components.module';
import { CoreModule } from '../../../core/core.module';
import { MaterialModule } from '../../../shared/material.module';
import { I18nModule } from '../../../shared/i18n/i18n.module';
import { DeviceService } from '../../../shared/services/device/device.service';
import { DeviceGroupService } from '../../../shared/services/device-group/device-group.service';
import { AuthService } from '../../../shared/services/auth/auth.service';
import { ToastrService } from '../../../shared/services/toastr/toastr.service';

describe('DevicesListComponent navigation', () => {
    let fixture: ComponentFixture<DevicesListComponent>;
    let component: DevicesListComponent;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            declarations: [DevicesListComponent],
            imports: [ComponentsModule, CoreModule, MaterialModule, I18nModule, NoopAnimationsModule, RouterTestingModule],
            providers: [
                { provide: DeviceService, useValue: {
                    getAllDevices: () => of([{ id: 'device-1', name: 'Kitchen sensor', description: 'Temperature', status: 'ACTIVE', tags: [] }]),
                    getDeviceTags: () => of([]),
                    subscribeToDeviceStatus: () => NEVER,
                } },
                { provide: DeviceGroupService, useValue: { list: () => of([]) } },
                { provide: AuthService, useValue: { hasRole: () => false } },
                { provide: ToastrService, useValue: jasmine.createSpyObj('ToastrService', ['showSuccess', 'showError']) },
                { provide: ActivatedRoute, useValue: { snapshot: { queryParamMap: convertToParamMap({}) } } },
            ],
        }).compileComponents();
        fixture = TestBed.createComponent(DevicesListComponent);
        component = fixture.componentInstance;
        fixture.detectChanges();
    });

    it('navigates through a button without triggering row navigation', () => {
        const router = TestBed.inject(Router);
        const navigate = spyOn(router, 'navigateByUrl').and.resolveTo(true);
        const rowClick = spyOn(component, 'onRowClick');
        const button: HTMLButtonElement = fixture.debugElement.query(By.directive(RouterLink)).nativeElement;

        expect(button.tagName).toBe('BUTTON');
        expect(button.type).toBe('button');
        expect(button.textContent).toContain('Kitchen sensor');
        expect(fixture.nativeElement.querySelector('a')).toBeNull();
        button.click();

        expect(rowClick).not.toHaveBeenCalled();
        expect(navigate).toHaveBeenCalledTimes(1);
        expect(router.serializeUrl(navigate.calls.mostRecent().args[0] as any)).toBe('/devices/device-1');
    });

    for (const key of ['Enter', ' ']) {
        it(`does not trigger row navigation when the detail button receives ${key === ' ' ? 'Space' : key}`, () => {
            const rowClick = spyOn(component, 'onRowClick');
            const button = fixture.debugElement.query(By.directive(RouterLink)).nativeElement;
            button.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
            expect(rowClick).not.toHaveBeenCalled();
        });
    }

    it('preserves keyboard navigation on the row itself', () => {
        const rowClick = spyOn(component, 'onRowClick');
        const row = fixture.nativeElement.querySelector('.device-list__clickable-row');
        row.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
        expect(rowClick).toHaveBeenCalledWith(component.dataSource.data[0]);
    });

    it('does not hijack keyboard activation on any nested row action', () => {
        const rowClick = spyOn(component, 'onRowClick');
        const buttons = fixture.nativeElement.querySelectorAll('td button');
        expect(buttons.length).toBeGreaterThan(1);
        for (const button of buttons) {
            for (const key of ['Enter', ' ']) {
                const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true });
                button.dispatchEvent(event);
                expect(event.defaultPrevented).toBeFalse();
            }
        }
        expect(rowClick).not.toHaveBeenCalled();
    });
});
