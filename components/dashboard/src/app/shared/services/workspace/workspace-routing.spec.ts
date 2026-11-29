import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { FormControl, ReactiveFormsModule } from '@angular/forms';
import { MatDialog } from '@angular/material/dialog';
import { Router, provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { Apollo } from 'apollo-angular';
import { firstValueFrom, of, throwError } from 'rxjs';
import { unsavedChangesGuard } from '../../../core/guards/unsaved-changes.guard';
import { ComponentsModule } from '../../components/components.module';
import { WorkspacesGQL } from '../../graphql/generated';
import { AuthGuard } from '../../guards/auth.guard';
import { AuthService } from '../auth/auth.service';
import { WorkspaceContextService } from './workspace-context.service';
import { WorkspaceNavigationService } from './workspace-navigation.service';
import { WorkspaceService } from './workspace.service';

@Component({ standalone: false, template: '<input [formControl]="name" />' })
class EditedPage {
    readonly name = new FormControl('original');
    hasUnsavedChanges(): boolean { return this.name.dirty; }
}
@Component({ standalone: false, template: '<h1>Destination</h1>' })
class DestinationPage {}

describe('workspace routing boundaries', () => {
    afterEach(() => localStorage.removeItem('iot.workspace.routing-test'));
    async function fixture(guarded = false) {
        const personal = { id: 'personal', name: 'Personal', role: 'ADMIN', isPersonal: true };
        const team = { id: 'team', name: 'Team', role: 'ADMIN', isPersonal: false };
        const query = jasmine.createSpyObj('query', ['fetch']);
        query.fetch.and.returnValue(of({ data: { workspaces: [personal, team], activeWorkspace: personal } }));
        const navigation = jasmine.createSpyObj('navigation', ['reload']);
        const client = { stop: jasmine.createSpy('stop'), cache: { restore: jasmine.createSpy('restore') } };
        await TestBed.configureTestingModule({
            declarations: [EditedPage, DestinationPage], imports: [ComponentsModule, ReactiveFormsModule],
            providers: [
                provideRouter([
                    { path: 'edit', component: EditedPage, canDeactivate: [unsavedChangesGuard] },
                    { path: 'home', component: DestinationPage, canActivate: [AuthGuard] },
                    { path: 'deep-link', component: DestinationPage, canActivate: guarded ? [AuthGuard] : [] },
                ]),
                { provide: WorkspacesGQL, useValue: query },
                { provide: WorkspaceNavigationService, useValue: navigation },
                { provide: Apollo, useValue: { client } },
                { provide: AuthService, useValue: { isLoggedIn: () => true, getCurrentUser: () => ({ userId: 'routing-test' }) } },
            ],
        }).compileComponents();
        const service = TestBed.inject(WorkspaceService);
        service.load('routing-test').subscribe();
        client.stop.calls.reset(); client.cache.restore.calls.reset();
        return { harness: await RouterTestingHarness.create(), service, context: TestBed.inject(WorkspaceContextService), navigation, query, client };
    }

    it('uses the real Material discard guard before any session/cache mutation', async () => {
        const { harness, service, context, navigation, client } = await fixture();
        const page = await harness.navigateByUrl('/edit', EditedPage);
        page.name.setValue('unsaved draft'); page.name.markAsDirty();
        const generation = context.generation;
        const stored = localStorage.getItem('iot.workspace.routing-test');
        const session = sessionStorage.getItem('user_Data');
        const dialogs = TestBed.inject(MatDialog);
        const opened = firstValueFrom(dialogs.afterOpened);
        const cancelled = service.select('team');
        const dialog = await opened;
        expect(dialog.componentInstance.data.title).toBe('Discard unsaved changes?');
        expect(context.generation).toBe(generation); expect(context.active?.id).toBe('personal');
        expect(client.stop).not.toHaveBeenCalled(); expect(client.cache.restore).not.toHaveBeenCalled();
        dialog.close(false); await cancelled;
        expect(TestBed.inject(Router).url).toBe('/edit'); expect(page.name.value).toBe('unsaved draft');
        expect(localStorage.getItem('iot.workspace.routing-test')).toBe(stored);
        expect(sessionStorage.getItem('user_Data')).toBe(session); expect(navigation.reload).not.toHaveBeenCalled();

        const secondOpened = firstValueFrom(dialogs.afterOpened);
        const accepted = service.select('team');
        (await secondOpened).close(true); await accepted;
        expect(context.active?.id).toBe('team'); expect(context.generation).toBe(generation + 1);
        expect(client.stop).toHaveBeenCalledTimes(1); expect(client.cache.restore).toHaveBeenCalledOnceWith({});
        expect(navigation.reload).toHaveBeenCalledTimes(1);
    });

    it('replays a protected deep link after a failed bootstrap and successful Retry', async () => {
        const { harness, service, query } = await fixture(true);
        query.fetch.and.returnValue(throwError(() => new Error('temporarily offline')));
        await harness.navigateByUrl('/deep-link');
        expect(TestBed.inject(Router).url).not.toBe('/deep-link');
        const personal = { id: 'personal', name: 'Personal', role: 'ADMIN', isPersonal: true };
        query.fetch.and.returnValue(of({ data: { workspaces: [personal], activeWorkspace: personal } }));
        service.load('routing-test').subscribe();
        expect(await service.retryNavigation()).toBeTrue();
        expect(TestBed.inject(Router).url).toBe('/deep-link');
        expect(harness.routeNativeElement?.textContent).toContain('Destination');
    });
    it('also switches from /home despite the router ignoring same-URL navigation by default', async () => {
        const { harness, service, context, navigation } = await fixture();
        await harness.navigateByUrl('/home');
        await service.select('team');
        expect(context.active?.id).toBe('team'); expect(navigation.reload).toHaveBeenCalledTimes(1);
    });
});
