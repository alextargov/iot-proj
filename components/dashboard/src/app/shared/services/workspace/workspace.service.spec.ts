import { of, Subject } from 'rxjs';
import { WorkspaceContextService } from './workspace-context.service';
import { WorkspaceService } from './workspace.service';
import { ActiveWorkspace } from './workspace-context.service';

describe('WorkspaceService', () => {
    afterEach(() => localStorage.removeItem('iot.workspace.workspace-service-test'));
    const personal: ActiveWorkspace = { id: 'personal', name: 'Personal', role: 'ADMIN', isPersonal: true };
    function fixture(query: any) {
        const context = new WorkspaceContextService();
        const router = jasmine.createSpyObj('router', ['navigateByUrl']); router.navigateByUrl.and.resolveTo(true);
        const navigation = jasmine.createSpyObj('navigation', ['reload']);
        const service = new WorkspaceService(query, context, router, navigation, {} as any);
        return { service, context, router, navigation };
    }
    it('validates a saved selection without sending its header on the bootstrap query', () => {
        localStorage.setItem('iot.workspace.workspace-service-test', 'removed-membership');
        const query = jasmine.createSpyObj('query', ['fetch']);
        query.fetch.and.returnValue(of({ data: { workspaces: [personal], activeWorkspace: personal } }));
        const { service, context } = fixture(query);
        service.load('workspace-service-test').subscribe();
        expect(query.fetch.calls.mostRecent().args[0].context.skipWorkspace).toBeTrue();
        expect(context.id).toBe('personal');
        service.load('workspace-service-test').subscribe();
        expect(query.fetch.calls.count()).toBe(2);
    });
    it('does not reactivate an old session from a late response after logout', () => {
        const response = new Subject<any>();
        const query = jasmine.createSpyObj('query', ['fetch']); query.fetch.and.returnValue(response);
        const { service, context } = fixture(query);
        let errored = false;
        service.load('workspace-service-test').subscribe({ error: () => { errored = true; } });
        context.clear();
        const workspace = { id: 'old', name: 'Old', role: 'ADMIN', isPersonal: true };
        response.next({ data: { workspaces: [workspace], activeWorkspace: workspace } });
        expect(context.active).toBeNull(); expect(errored).toBeTrue();
    });
    it('shares only in-flight requests and refreshes roles and new organizations after completion', () => {
        const first = new Subject<any>();
        const query = jasmine.createSpyObj('query', ['fetch']); query.fetch.and.returnValue(first);
        const { service, context } = fixture(query);
        service.load('workspace-service-test').subscribe();
        service.load('workspace-service-test').subscribe();
        expect(query.fetch).toHaveBeenCalledTimes(1);
        first.next({ data: { workspaces: [personal], activeWorkspace: personal } }); first.complete();
        const demoted = { ...personal, role: 'VIEWER' };
        const organization = { id: 'new-organization', name: 'New', role: 'ADMIN', isPersonal: false };
        query.fetch.and.returnValue(of({ data: { workspaces: [demoted, organization], activeWorkspace: demoted } }));
        service.load('workspace-service-test').subscribe();
        expect(query.fetch).toHaveBeenCalledTimes(2);
        expect(context.active?.role).toBe('VIEWER');
        expect(context.globalRole).toBe('VIEWER');
        expect(service.workspaces$.value.map(w => w.id)).toEqual(['personal', 'new-organization']);
    });
    it('clears prior-account workspace names on a session boundary, before the next load', () => {
        const query = jasmine.createSpyObj('query', ['fetch']);
        query.fetch.and.returnValue(of({ data: { workspaces: [personal], activeWorkspace: personal } }));
        const { service, context } = fixture(query);
        service.load('workspace-service-test').subscribe();
        context.clear();
        expect(service.workspaces).toEqual([]); expect(service.workspaces$.value).toEqual([]);
        expect(context.globalRole).toBeNull();
    });
    it('does not let an invalidated late response overwrite fresh memberships', () => {
        const old = new Subject<any>(); const fresh = new Subject<any>();
        const query = jasmine.createSpyObj('query', ['fetch']); query.fetch.and.returnValues(old, fresh);
        const { service, context } = fixture(query);
        service.load('workspace-service-test').subscribe({ error: () => undefined });
        service.invalidate();
        service.load('workspace-service-test').subscribe();
        fresh.next({ data: { workspaces: [{ ...personal, role: 'VIEWER' }], activeWorkspace: { ...personal, role: 'VIEWER' } } }); fresh.complete();
        old.next({ data: { workspaces: [personal], activeWorkspace: personal } }); old.complete();
        expect(context.active?.role).toBe('VIEWER');
        expect(query.fetch.calls.mostRecent().args[0].context.queryDeduplication).toBeFalse();
    });
    it('does not switch tenancy while navigation is pending or cancelled', async () => {
        const query = jasmine.createSpyObj('query', ['fetch']);
        const team: ActiveWorkspace = { id: 'team', name: 'Team', role: 'ADMIN', isPersonal: false };
        query.fetch.and.returnValue(of({ data: { workspaces: [personal, team], activeWorkspace: personal } }));
        const { service, context, router, navigation } = fixture(query);
        service.load('workspace-service-test').subscribe();
        const generation = context.generation;
        let finish!: (accepted: boolean) => void;
        router.navigateByUrl.and.returnValue(new Promise<boolean>(resolve => finish = resolve));
        const selection = service.select('team');
        expect(context.active?.id).toBe('personal'); expect(context.generation).toBe(generation);
        expect(navigation.reload).not.toHaveBeenCalled();
        finish(false); await selection;
        expect(context.active?.id).toBe('personal'); expect(context.generation).toBe(generation);
        expect(navigation.reload).not.toHaveBeenCalled();
    });
    it('never resumes a cancelled deep link belonging to an earlier account', () => {
        const { service, context, router } = fixture({});
        context.setUser('workspace-service-test');
        service.rememberNavigation('/widgets/edit/old');
        context.clear(); context.setUser('another-account');
        expect(service.retryNavigation()).toBeUndefined();
        expect(router.navigateByUrl).not.toHaveBeenCalled();
    });
});
