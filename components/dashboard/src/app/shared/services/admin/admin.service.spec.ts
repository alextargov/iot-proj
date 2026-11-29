import { of, throwError } from 'rxjs';
import { AdminService } from './admin.service';
import { Role } from '../../graphql/generated';

describe('admin workspace invalidation', () => {
    function fixture() {
        const mutation = jasmine.createSpyObj('mutation', ['mutate']); mutation.mutate.and.returnValue(of({ data: {} }));
        const workspaces = jasmine.createSpyObj('workspaces', ['invalidate']);
        const service = new AdminService({} as any, mutation, {} as any, mutation, mutation, mutation, mutation, mutation, mutation, workspaces);
        return { service, mutation, workspaces };
    }
    it('invalidates workspace memberships after each successful organization, member or account-role mutation', () => {
        const { service, workspaces } = fixture();
        service.createOrganization('New').subscribe(); service.renameOrganization('org', 'Renamed').subscribe();
        service.deleteOrganization('org').subscribe(); service.addMember('org', 'user', Role.Admin).subscribe();
        service.updateMemberRole('org', 'user', Role.Viewer).subscribe(); service.removeMember('org', 'user').subscribe();
        service.updateUserRole('user', Role.Viewer).subscribe();
        expect(workspaces.invalidate).toHaveBeenCalledTimes(7);
    });
    it('does not invalidate memberships on a failed mutation', () => {
        const { service, mutation, workspaces } = fixture();
        mutation.mutate.and.returnValue(throwError(() => new Error('denied')));
        service.createOrganization('New').subscribe({ error: () => undefined });
        expect(workspaces.invalidate).not.toHaveBeenCalled();
    });
});
