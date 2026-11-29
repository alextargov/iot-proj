import { TestBed } from '@angular/core/testing';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { Apollo } from 'apollo-angular';
import { GraphQLModule } from './graphql.module';
import { ToastrService } from '../services/toastr/toastr.service';
import { WorkspaceContextService } from '../services/workspace/workspace-context.service';
import { WorkspaceService } from '../services/workspace/workspace.service';

describe('session transport injection', () => {
    it('constructs the real Apollo/auth/workspace graph without a dependency cycle', () => {
        TestBed.configureTestingModule({ imports: [GraphQLModule], providers: [
            provideRouter([]), provideHttpClientTesting(), { provide: 'app.config', useValue: {} },
            { provide: ToastrService, useValue: jasmine.createSpyObj('toast', ['showError']) },
        ] });
        const service = TestBed.inject(WorkspaceService);
        const client = TestBed.inject(Apollo).client;
        const stop = spyOn(client, 'stop').and.callThrough();
        const restore = spyOn(client.cache, 'restore').and.callThrough();
        TestBed.inject(WorkspaceContextService).clear();
        expect(service.workspaces).toEqual([]);
        expect(stop).toHaveBeenCalledTimes(1); expect(restore).toHaveBeenCalledOnceWith({});
    });
});
