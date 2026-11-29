import { ComponentFixture, TestBed } from '@angular/core/testing';
import { NoopAnimationsModule } from '@angular/platform-browser/animations';
import { ActivatedRoute, convertToParamMap, Router, RouterLink } from '@angular/router';
import { By } from '@angular/platform-browser';
import { RouterTestingModule } from '@angular/router/testing';
import { of } from 'rxjs';

import { WidgetsComponent } from './widgets.component';
import { ComponentsModule } from '../../../shared/components/components.module';
import { CoreModule } from '../../../core/core.module';
import { MaterialModule } from '../../../shared/material.module';
import { I18nModule } from '../../../shared/i18n/i18n.module';
import { WidgetService } from '../../../shared/services/widget/widget.service';
import { AuthService } from '../../../shared/services/auth/auth.service';
import { ToastrService } from '../../../shared/services/toastr/toastr.service';

describe('WidgetsComponent', () => {
    let component: WidgetsComponent;
    let fixture: ComponentFixture<WidgetsComponent>;
    let widgets: jasmine.SpyObj<WidgetService>;

    beforeEach(async () => {
        widgets = jasmine.createSpyObj('WidgetService', ['getAll']);
        widgets.getAll.and.returnValue(of([
            { id: 'widget-1', name: 'Kitchen automation', description: 'Kitchen controls', status: 'ACTIVE', schedule: null, createdAt: '2026-11-01T00:00:00Z' } as any,
        ]));
        await TestBed.configureTestingModule({
            declarations: [WidgetsComponent],
            imports: [ComponentsModule, CoreModule, MaterialModule, I18nModule, NoopAnimationsModule, RouterTestingModule],
            providers: [
                { provide: WidgetService, useValue: widgets },
                { provide: AuthService, useValue: { hasRole: () => false } },
                { provide: ToastrService, useValue: jasmine.createSpyObj('ToastrService', ['showSuccess', 'showError']) },
                { provide: ActivatedRoute, useValue: { snapshot: { queryParamMap: convertToParamMap({}) } } },
            ],
            teardown: { destroyAfterEach: false },
        }).compileComponents();
    });

    beforeEach(() => {
        fixture = TestBed.createComponent(WidgetsComponent);
        component = fixture.componentInstance;
        fixture.detectChanges();
    });

    it('should create', () => {
        expect(component).toBeTruthy();
        expect(widgets.getAll).toHaveBeenCalledTimes(1);
        expect(fixture.nativeElement.textContent).toContain('Kitchen automation');
    });

    it('uses a detail button and Angular routing without viewer write actions', () => {
        const router = TestBed.inject(Router);
        const navigate = spyOn(router, 'navigateByUrl').and.resolveTo(true);
        const button: HTMLButtonElement = fixture.debugElement.query(By.directive(RouterLink)).nativeElement;
        expect(button.tagName).toBe('BUTTON');
        expect(button.type).toBe('button');
        expect(button.textContent).toContain('Kitchen automation');
        expect(fixture.nativeElement.querySelector('a')).toBeNull();
        button.click();
        expect(navigate).toHaveBeenCalledTimes(1);
        expect(router.serializeUrl(navigate.calls.mostRecent().args[0] as any)).toBe('/widgets/widget-1');
        expect(component.buttons).toEqual([]);
    });

    it('filters loaded widgets without replacing the real table template', () => {
        component.applyFilter({ target: { value: 'no matching widget' } } as any);
        fixture.detectChanges();
        expect(component.dataSource.filteredData).toEqual([]);
    });
});
