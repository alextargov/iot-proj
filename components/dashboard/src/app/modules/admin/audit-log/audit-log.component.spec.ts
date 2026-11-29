import { of } from 'rxjs';
import { AuditLogComponent } from './audit-log.component';
import { I18nService } from '../../../shared/i18n/i18n.service';

describe('AuditLogComponent', () => {
    it('applies current-page filters on a later page without fetching or resetting its cursor', () => {
        const query = jasmine.createSpyObj('audit', ['fetch']);
        query.fetch.and.returnValues(
            of({ data: { auditLogs: { data: [{ id: '1', userId: 'other' }], totalCount: 2, pageInfo: { endCursor: 'next', hasNextPage: true } } } }),
            of({ data: { auditLogs: { data: [{ id: '2', userId: 'target' }], totalCount: 2, pageInfo: { endCursor: 'end', hasNextPage: false } } } }),
        );
        const component = new AuditLogComponent(query, new I18nService(document));
        component.refresh(); component.next(); component.actor = 'target'; component.applyFilters();
        expect(component.page).toBe(1); expect(component.filtered.map(e => e.id)).toEqual(['2']);
        expect(query.fetch).toHaveBeenCalledTimes(2);
        component.ngOnDestroy();
    });
    it('pages with cursors and composes case-insensitive filters', () => {
        const query = jasmine.createSpyObj('audit', ['fetch']);
        query.fetch.and.returnValue(of({ data: { auditLogs: { data: [
            { id: '1', userId: 'actor-a', action: 'UPDATE', resourceType: 'device', resourceId: 'device-a' },
            { id: '2', userId: 'actor-b', action: 'DELETE', resourceType: 'widget', resourceId: 'widget-b' },
        ], totalCount: 100, pageInfo: { endCursor: 'next', hasNextPage: true } } } }));
        const component = new AuditLogComponent(query, new I18nService(document)); component.refresh();
        component.action = 'update'; component.resourceType = 'DEVICE';
        expect(component.filtered.map(e => e.id)).toEqual(['1']);
        component.next(); expect(query.fetch.calls.mostRecent().args[0].variables.after).toBe('next');
        component.previous(); expect(query.fetch.calls.mostRecent().args[0].variables.after).toBeNull();
        component.clear(); expect(component.filtered.length).toBe(2); component.ngOnDestroy();
    });
});
