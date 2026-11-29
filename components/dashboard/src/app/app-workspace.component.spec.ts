import { FormControl, NgModel } from '@angular/forms';
import { AppComponent } from './app.component';
import { I18nService } from './shared/i18n/i18n.service';
import { WorkspaceContextService } from './shared/services/workspace/workspace-context.service';

describe('workspace selector cancellation', () => {
    afterEach(() => localStorage.removeItem('iot.workspace.selector-test'));
    it('restores the visible selection and leaves the edit/session context intact', async () => {
        const context = new WorkspaceContextService(); context.setUser('selector-test');
        context.activate({ id: 'personal', name: 'Personal', role: 'ADMIN', isPersonal: true });
        const generation = context.generation;
        const select = jasmine.createSpy('select').and.resolveTo();
        const app = new AppComponent({} as any, {} as any, {} as any, {} as any, {} as any,
            {} as any, {} as any, {} as any, {} as any, new I18nService(document), context,
            { select } as any, {} as any, document);
        const control = new FormControl('rejected-team');
        await app.selectWorkspace('rejected-team', { control } as NgModel);
        expect(control.value).toBe('personal'); expect(context.generation).toBe(generation);
        expect(context.active?.id).toBe('personal'); expect(app.workspaceLoading).toBeFalse();
    });
});
