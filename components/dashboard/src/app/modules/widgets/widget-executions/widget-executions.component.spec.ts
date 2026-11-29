import { of, Subject, throwError } from 'rxjs';
import { WidgetExecutionsComponent } from './widget-executions.component';
import { I18nService } from '../../../shared/i18n/i18n.service';
import { TestBed } from '@angular/core/testing';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { MaterialModule } from '../../../shared/material.module';
import { I18nModule } from '../../../shared/i18n/i18n.module';
import { AuthService } from '../../../shared/services/auth/auth.service';
import { WidgetExecutionsGQL, WidgetExecutionLogsGQL } from '../../../shared/graphql/generated';

describe('WidgetExecutionsComponent', () => {
    it('uses server cursors and resets history on refresh', () => {
        const query = jasmine.createSpyObj('history', ['fetch']);
        query.fetch.and.returnValues(
            of({ data: { widgetExecutions: { data: [{ id: 'run1' }], totalCount: 2, pageInfo: { endCursor: 'cursor1', hasNextPage: true } } } }),
            of({ data: { widgetExecutions: { data: [{ id: 'run2' }], totalCount: 2, pageInfo: { endCursor: 'cursor2', hasNextPage: false } } } }),
            of({ data: { widgetExecutions: { data: [], totalCount: 0, pageInfo: { endCursor: '', hasNextPage: false } } } }),
        );
        const component = new WidgetExecutionsComponent(query, {} as any, new I18nService(document), { hasRole: () => true } as any);
        component.widgetId = 'widget'; component.refresh(); component.load();
        expect(query.fetch.calls.argsFor(1)[0].variables.after).toBe('cursor1');
        expect(component.executions.length).toBe(2);
        component.refresh(); expect(component.executions.length).toBe(0);
        expect(query.fetch.calls.argsFor(2)[0].variables.after).toBeNull();
    });
    it('cancels old log requests and exposes log errors', () => {
        const first = new Subject<any>(); const second = new Subject<any>();
        const logs = jasmine.createSpyObj('logs', ['fetch']); logs.fetch.and.returnValues(first, second, throwError(() => new Error('unavailable')));
        const component = new WidgetExecutionsComponent({} as any, logs, new I18nService(document), { hasRole: () => true } as any);
        component.widgetId = 'widget';
        component.select({ id: 'first' } as any); component.select({ id: 'second' } as any);
        first.next({ data: { widgetExecutionLogs: 'stale' } }); expect(component.logs).toBe('');
        second.next({ data: { widgetExecutionLogs: 'current' } }); expect(component.logs).toBe('current');
        component.loadLogs(); expect(component.logsError).toBeTrue(); expect(component.logsLoading).toBeFalse();
        component.ngOnDestroy();
    });
    it('allows viewer history but never fetches operator-only logs', () => {
        const logs = jasmine.createSpyObj('logs', ['fetch']);
        const component = new WidgetExecutionsComponent({} as any, logs, new I18nService(document), { hasRole: () => false } as any);
        component.select({ id: 'run' } as any);
        expect(component.selected).toBeNull(); expect(logs.fetch).not.toHaveBeenCalled();
    });
});

describe('execution history accessible viewer UI', () => {
    it('renders a named history section and deployment-only semantics without a forbidden log control', async () => {
        const history = jasmine.createSpyObj('history', ['fetch']);
        history.fetch.and.returnValue(of({ data: { widgetExecutions: { data: [
            { id: 'run', widgetId: 'widget', status: 'READY', trigger: 'MANUAL', createdAt: '2026-11-01T00:00:00Z', message: 'Ready' },
        ], totalCount: 1, pageInfo: { endCursor: '', hasNextPage: false } } } }));
        await TestBed.configureTestingModule({
            declarations: [WidgetExecutionsComponent],
            imports: [CommonModule, FormsModule, MaterialModule, I18nModule],
            providers: [
                { provide: WidgetExecutionsGQL, useValue: history },
                { provide: WidgetExecutionLogsGQL, useValue: jasmine.createSpyObj('logs', ['fetch']) },
                { provide: AuthService, useValue: { hasRole: () => false } },
            ],
        }).compileComponents();
        const i18n = TestBed.inject(I18nService); const locale = i18n.locale; i18n.setLocale('en');
        const fixture = TestBed.createComponent(WidgetExecutionsComponent);
        fixture.componentRef.setInput('widgetId', 'widget'); fixture.detectChanges();
        const element: HTMLElement = fixture.nativeElement;
        expect(element.querySelector('section')?.getAttribute('aria-label')).toBe('Execution history');
        expect(element.textContent).toContain('Deployment readiness is not JavaScript completion.');
        expect(element.textContent).toContain('Execution logs require the workspace OPERATOR role.');
        expect(element.querySelector('.operations-table button')).toBeNull();
        i18n.setLocale('de'); fixture.detectChanges();
        expect(element.querySelector('section')?.getAttribute('aria-label')).toBe('Ausführungsverlauf');
        i18n.setLocale(locale);
    });
});
