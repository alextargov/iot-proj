import { WorkspaceContextService } from './workspace-context.service';
import { AuthService } from '../auth/auth.service';

describe('WorkspaceContextService', () => {
    let oldUser: string | null;
    beforeEach(() => { oldUser = localStorage.getItem('user_Data'); });
    afterEach(() => {
        if (oldUser === null) localStorage.removeItem('user_Data'); else localStorage.setItem('user_Data', oldUser);
        localStorage.removeItem('iot.workspace.workspace-test-user');
        localStorage.removeItem('iot.workspace.workspace-other-user');
    });
    it('uses active membership for permissions without overwriting the global user role', () => {
        const stored = JSON.stringify({ userId: 'workspace-test-user', name: 'admin', role: 'ADMIN' });
        localStorage.setItem('user_Data', stored);
        const context = new WorkspaceContextService(); context.setUser('workspace-test-user');
        context.setGlobalRole('ADMIN');
        context.activate({ id: 'organization', name: 'Shared', role: 'VIEWER', isPersonal: false });
        const auth = new AuthService({} as any, {} as any, { get: () => '' } as any, context);
        expect(auth.hasRole('OPERATOR')).toBeFalse();
        expect(auth.hasRole('VIEWER')).toBeTrue();
        expect(auth.hasGlobalRole('ADMIN')).toBeTrue();
        expect(localStorage.getItem('user_Data')).toBe(stored);
        context.setGlobalRole('VIEWER');
        expect(auth.hasGlobalRole('ADMIN')).toBeFalse();
        expect(localStorage.getItem('user_Data')).toBe(stored);
    });
    it('isolates persisted selections by user and clears session context', () => {
        const context = new WorkspaceContextService(); context.setUser('workspace-test-user');
        context.activate({ id: 'workspace-a', name: 'A', role: 'ADMIN', isPersonal: false });
        context.setUser('workspace-other-user');
        expect(context.id).toBeNull();
        expect(context.active).toBeNull();
        context.setUser('workspace-test-user');
        expect(context.id).toBe('workspace-a');
        context.clear();
        expect(context.active).toBeNull(); expect(context.id).toBeNull();
    });
    it('fails closed before workspace validation', () => {
        const context = new WorkspaceContextService(); context.clear();
        const auth = new AuthService({} as any, {} as any, { get: () => '' } as any, context);
        expect(auth.hasRole('ADMIN')).toBeFalse();
    });
});
