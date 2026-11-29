import { Injectable, OnDestroy } from '@angular/core';
import { Router } from '@angular/router';
import { BehaviorSubject, Observable, Subject, Subscription, defer, finalize, map, shareReplay, skip, tap } from 'rxjs';
import { WorkspacesGQL } from '../../graphql/generated';
import { ActiveWorkspace, WorkspaceContextService } from './workspace-context.service';
import { ApolloSessionIsolationService } from '../../graphql/session-isolation';
import { WorkspaceNavigationService } from './workspace-navigation.service';

@Injectable({ providedIn: 'root' })
export class WorkspaceService implements OnDestroy {
    private pending?: Observable<ActiveWorkspace[]>;
    private loadedFor: string | null = null;
    private loadedGeneration = -1;
    private requestVersion = 0;
    private failedNavigation?: { url: string; generation: number };
    private readonly boundarySubscription: Subscription;
    readonly workspaces$ = new BehaviorSubject<ActiveWorkspace[]>([]);
    readonly invalidated$ = new Subject<void>();
    readonly loadError$ = new BehaviorSubject(false);
    workspaces: ActiveWorkspace[] = [];
    constructor(private query: WorkspacesGQL, private context: WorkspaceContextService,
        private router: Router, private navigation: WorkspaceNavigationService,
        _isolation: ApolloSessionIsolationService) {
        // The isolation dependency stops Apollo before this clears shell data.
        this.boundarySubscription = context.generation$.pipe(skip(1)).subscribe(() => {
            this.requestVersion++;
            this.pending = undefined; this.loadedFor = null; this.failedNavigation = undefined;
            this.workspaces = []; this.workspaces$.next([]); this.loadError$.next(false);
        });
    }

    ngOnDestroy(): void { this.boundarySubscription.unsubscribe(); }

    get sessionGeneration(): number { return this.context.generation; }

    load(userId: string): Observable<ActiveWorkspace[]> {
        this.context.setUser(userId);
        if (this.loadedFor !== userId || this.loadedGeneration !== this.context.generation) {
            this.pending = undefined; this.workspaces = []; this.workspaces$.next([]);
            this.loadedFor = userId; this.loadedGeneration = this.context.generation;
        }
        if (!this.pending) {
            const generation = this.context.generation;
            const version = this.requestVersion;
            const request = defer(() => {
                this.loadError$.next(false);
                return this.query.fetch({ fetchPolicy: 'network-only', context: { skipWorkspace: true, queryDeduplication: false } });
            }).pipe(
                map(({ data }) => {
                    if (this.context.generation !== generation || this.requestVersion !== version) throw new Error('Session changed');
                    this.workspaces = data.workspaces;
                    const personal = this.workspaces.find(w => w.isPersonal);
                    if (personal) this.context.setGlobalRole(personal.role);
                    const selected = this.workspaces.find(w => w.id === this.context.id) ?? data.activeWorkspace;
                    if (this.context.active && this.context.active.id !== selected.id) {
                        // A removed membership cannot keep the old page/cache alive
                        // under a fallback personal tenant.
                        this.context.switchWorkspace(selected);
                        this.navigation.reload();
                        throw new Error('Workspace changed');
                    }
                    this.context.activate(selected);
                    this.workspaces$.next(this.workspaces);
                    return this.workspaces;
                }),
                tap({ error: () => {
                    if (generation === this.context.generation && version === this.requestVersion) this.loadError$.next(true);
                } }),
                finalize(() => { if (this.pending === request) this.pending = undefined; }),
                shareReplay({ bufferSize: 1, refCount: true }),
            );
            this.pending = request;
        }
        return this.pending;
    }

    invalidate(): void {
        this.requestVersion++;
        this.pending = undefined;
        this.invalidated$.next();
    }
    rememberNavigation(url: string, generation = this.context.generation): void {
        if (generation === this.context.generation) this.failedNavigation = { url, generation };
    }
    retryNavigation(): Promise<boolean> | undefined {
        const failed = this.failedNavigation;
        this.failedNavigation = undefined;
        if (failed?.generation === this.context.generation) return this.router.navigateByUrl(failed.url);
        return undefined;
    }

    /** Run real canDeactivate guards before mutating tenancy or disposing data. */
    async select(id: string): Promise<void> {
        if (!this.workspaces.some(w => w.id === id) || this.context.active?.id === id) return;
        const generation = this.context.generation;
        if (!await this.router.navigateByUrl('/home', { onSameUrlNavigation: 'reload' })) return;
        if (generation !== this.context.generation) return;
        const workspace = this.workspaces.find(w => w.id === id);
        if (!workspace) return;
        this.context.switchWorkspace(workspace);
        this.navigation.reload();
    }
    clear(): void {
        this.pending = undefined; this.loadedFor = null; this.failedNavigation = undefined;
        this.workspaces = []; this.workspaces$.next([]); this.context.clear();
    }
}
