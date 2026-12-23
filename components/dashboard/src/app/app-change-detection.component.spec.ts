import { BreakpointObserver } from '@angular/cdk/layout';
import { ErrorHandler, NgZone, ɵprovideZonelessChangeDetectionInternal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { BehaviorSubject, of, Subject } from 'rxjs';

import { AppComponent } from './app.component';
import { AppModule } from './app.module';
import { appBootstrapOptions } from './app-bootstrap.config';
import { AuthService } from './shared/services/auth/auth.service';
import { DashboardLayoutService } from './shared/services/dashboard-layout/dashboard-layout.service';
import { EventBusService } from './shared/services/eventbus/eventbus.service';
import { ThemeService } from './shared/services/theme/theme.service';
import { WorkspaceContextService } from './shared/services/workspace/workspace-context.service';
import { WorkspaceService } from './shared/services/workspace/workspace.service';

describe('application bootstrap change detection', () => {
    let fixture: ComponentFixture<AppComponent>;
    let context: WorkspaceContextService;
    let workspaceResponse: Subject<any>;
    let layoutResponse: Subject<any>;
    let loggedIn: boolean;
    let errors: jasmine.SpyObj<ErrorHandler>;

    beforeEach(async () => {
        loggedIn = false;
        workspaceResponse = new Subject();
        layoutResponse = new Subject();
        errors = jasmine.createSpyObj('ErrorHandler', ['handleError']);
        await TestBed.configureTestingModule({
            imports: [AppModule],
            providers: [
                // TestBed otherwise chooses Zone.js when zone.js/testing is
                // loaded, unlike Angular 21's real bootstrapModule default.
                ...ɵprovideZonelessChangeDetectionInternal(),
                ...appBootstrapOptions.applicationProviders,
                provideHttpClientTesting(),
                { provide: ErrorHandler, useValue: errors },
                { provide: AuthService, useValue: {
                    isLoggedIn: () => loggedIn,
                    getCurrentUsername: () => loggedIn ? 'alex' : null,
                    getCurrentUser: () => loggedIn ? { userId: 'shell-regression' } : null,
                    hasRole: () => context.active?.role === 'ADMIN',
                    hasGlobalRole: () => false,
                } },
                { provide: WorkspaceService, useValue: {
                    workspaces$: new BehaviorSubject([]),
                    invalidated$: new Subject(),
                    loadError$: new BehaviorSubject(false),
                    load: () => workspaceResponse,
                    retryNavigation: () => undefined,
                } },
                { provide: DashboardLayoutService, useValue: { getLayouts: () => layoutResponse } },
                { provide: BreakpointObserver, useValue: { observe: () => of({ matches: false }) } },
                { provide: ThemeService, useValue: { current: 'light' } },
            ],
        }).compileComponents();
        context = TestBed.inject(WorkspaceContextService);
        context.setUser(null);
        fixture = TestBed.createComponent(AppComponent);
        fixture.autoDetectChanges();
        await fixture.whenStable();
    });

    afterEach(() => localStorage.removeItem('iot.workspace.shell-regression'));

    async function login(): Promise<void> {
        const zone = TestBed.inject(NgZone);
        await zone.run(() => Promise.resolve().then(() => {
            loggedIn = true;
            context.setUser('shell-regression');
            TestBed.inject(EventBusService).emit('onLoginChange', {});
        }));
        await fixture.whenStable();
    }

    it('uses a real Angular zone for the existing Zone.js/RxJS application', () => {
        expect(TestBed.inject(NgZone).constructor.name).not.toBe('NoopNgZone');
    });

    it('renders Guest → alex and workspace loading changes after asynchronous login', async () => {
        expect(fixture.nativeElement.querySelector('.name').textContent).toContain('Guest');
        await login();
        expect(fixture.nativeElement.querySelector('.name').textContent).toContain('alex');
        expect(fixture.nativeElement.querySelector('#app-workspace').disabled).toBeTrue();

        const personal = { id: 'personal', name: 'Personal', role: 'ADMIN' as const, isPersonal: true };
        await TestBed.inject(NgZone).run(() => Promise.resolve().then(() => {
            context.activate(personal);
            workspaceResponse.next([personal]);
        }));
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('#app-workspace').disabled).toBeFalse();
        expect(fixture.nativeElement.querySelector('#app-workspace option').textContent).toContain('ADMIN');
        expect(() => fixture.checkNoChanges()).not.toThrow();
        expect(errors.handleError).not.toHaveBeenCalled();
    });

    it('renders asynchronously added and removed dashboard menus without stale bindings', async () => {
        await login();
        const personal = { id: 'personal', name: 'Personal', role: 'ADMIN' as const, isPersonal: true };
        await TestBed.inject(NgZone).run(() => Promise.resolve().then(() => {
            context.activate(personal);
            workspaceResponse.next([personal]);
        }));
        await fixture.whenStable();
        const layouts = Array.from({ length: 20 }, (_, index) => ({ id: String(index), name: `Dashboard ${index}`, isDefault: index === 0 }));
        await TestBed.inject(NgZone).run(() => Promise.resolve().then(() => layoutResponse.next(layouts)));
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelectorAll('.dashboard-submenu__item-name').length).toBe(20);
        expect(fixture.nativeElement.querySelector('.dashboard-submenu__empty')).toBeNull();
        expect(() => fixture.checkNoChanges()).not.toThrow();

        await TestBed.inject(NgZone).run(() => Promise.resolve().then(() => layoutResponse.next([])));
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelectorAll('.dashboard-submenu__item-name').length).toBe(0);
        expect(fixture.nativeElement.querySelector('.dashboard-submenu__empty')).toBeTruthy();
        expect(() => fixture.checkNoChanges()).not.toThrow();
        expect(errors.handleError).not.toHaveBeenCalled();
    });
});
