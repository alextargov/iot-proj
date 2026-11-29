import { ComponentFixture, TestBed } from '@angular/core/testing';
import { NoopAnimationsModule } from '@angular/platform-browser/animations';
import { ActivatedRoute, convertToParamMap, Router, RouterLink } from '@angular/router';
import { By } from '@angular/platform-browser';
import { RouterTestingModule } from '@angular/router/testing';
import { of, throwError } from 'rxjs';
import { MonacoEditorModule } from 'ngx-monaco-editor-v2';

import { WidgetDetailsComponent } from './widget-details.component';
import { WidgetExecutionsComponent } from '../widget-executions/widget-executions.component';
import { ComponentsModule } from '../../../shared/components/components.module';
import { CoreModule } from '../../../core/core.module';
import { MaterialModule } from '../../../shared/material.module';
import { I18nModule } from '../../../shared/i18n/i18n.module';
import { WidgetService } from '../../../shared/services/widget/widget.service';
import { DeviceService } from '../../../shared/services/device/device.service';
import { AuthService } from '../../../shared/services/auth/auth.service';
import { ToastrService } from '../../../shared/services/toastr/toastr.service';
import { ConfirmDialogService } from '../../../shared/components/confirm-dialog/confirm-dialog.service';
import { WidgetExecutionsGQL, WidgetExecutionLogsGQL } from '../../../shared/graphql/generated';

describe('WidgetDetailsComponent', () => {
    let component: WidgetDetailsComponent;
    let fixture: ComponentFixture<WidgetDetailsComponent>;
    let widgets: jasmine.SpyObj<WidgetService>;
    let history: jasmine.SpyObj<WidgetExecutionsGQL>;

    beforeEach(async () => {
        widgets = jasmine.createSpyObj('WidgetService', ['getById', 'run', 'delete']);
        widgets.getById.and.returnValue(of({
            id: 'widget-1', name: 'Kitchen automation', description: 'Kitchen controls', status: 'ACTIVE',
            deviceIds: ['device-1'], code: null, schedule: null, lastExecutedAt: null,
            createdAt: '2026-11-01T00:00:00Z', updatedAt: '2026-11-01T00:00:00Z',
        } as any));
        history = jasmine.createSpyObj('WidgetExecutionsGQL', ['fetch']);
        history.fetch.and.returnValue(of({ data: { widgetExecutions: { data: [], totalCount: 0, pageInfo: { endCursor: '', hasNextPage: false } } } } as any));
        await TestBed.configureTestingModule({
            declarations: [WidgetDetailsComponent, WidgetExecutionsComponent],
            imports: [ComponentsModule, CoreModule, MaterialModule, I18nModule, NoopAnimationsModule, RouterTestingModule, MonacoEditorModule],
            providers: [
                { provide: ActivatedRoute, useValue: { snapshot: { paramMap: convertToParamMap({ id: 'widget-1' }) } } },
                { provide: WidgetService, useValue: widgets },
                { provide: DeviceService, useValue: { getAllDevices: () => of([{ id: 'device-1', name: 'Kitchen sensor' }]) } },
                { provide: AuthService, useValue: { hasRole: () => false } },
                { provide: ToastrService, useValue: jasmine.createSpyObj('ToastrService', ['showSuccess', 'showError']) },
                { provide: ConfirmDialogService, useValue: jasmine.createSpyObj('ConfirmDialogService', ['confirmDelete']) },
                { provide: WidgetExecutionsGQL, useValue: history },
                { provide: WidgetExecutionLogsGQL, useValue: jasmine.createSpyObj('WidgetExecutionLogsGQL', ['fetch']) },
            ],
            teardown: { destroyAfterEach: false },
        }).compileComponents();
    });

    beforeEach(() => {
        fixture = TestBed.createComponent(WidgetDetailsComponent);
        component = fixture.componentInstance;
        fixture.detectChanges();
    });

    it('should create', () => {
        expect(component).toBeTruthy();
        expect(widgets.getById).toHaveBeenCalledWith('widget-1');
        expect(fixture.nativeElement.textContent).toContain('Kitchen automation');
    });

    it('renders linked device navigation and the real execution history child', () => {
        const router = TestBed.inject(Router);
        const navigate = spyOn(router, 'navigateByUrl').and.resolveTo(true);
        const button: HTMLButtonElement = fixture.debugElement.query(By.directive(RouterLink)).nativeElement;
        expect(button.tagName).toBe('BUTTON');
        expect(button.type).toBe('button');
        expect(button.textContent).toContain('Kitchen sensor');
        expect(fixture.nativeElement.querySelector('a')).toBeNull();
        button.click();
        expect(navigate).toHaveBeenCalledTimes(1);
        expect(router.serializeUrl(navigate.calls.mostRecent().args[0] as any)).toBe('/devices/device-1');
        expect(component.executions).toBeTruthy();
        expect(history.fetch.calls.mostRecent().args[0]?.variables?.widgetId).toBe('widget-1');
    });

    it('renders the real error state when the widget cannot be loaded', () => {
        widgets.getById.and.returnValue(throwError(() => new Error('not found')));
        component.load('missing');
        fixture.detectChanges();
        expect(component.loadError).toBeTrue();
        expect(fixture.nativeElement.querySelector('app-error-state button')).toBeTruthy();
    });
});
