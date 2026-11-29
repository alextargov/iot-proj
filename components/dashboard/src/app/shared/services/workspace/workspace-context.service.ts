import { Injectable } from '@angular/core';
import { BehaviorSubject } from 'rxjs';
import type { Role } from '../auth/auth.service';

export interface ActiveWorkspace { id: string; name: string; role: Role; isPersonal: boolean; }

/** No Apollo dependency: safe to use in auth and transport factories. */
@Injectable({ providedIn: 'root' })
export class WorkspaceContextService {
    readonly active$ = new BehaviorSubject<ActiveWorkspace | null>(null);
    readonly id$ = new BehaviorSubject<string | null>(null);
    readonly globalRole$ = new BehaviorSubject<Role | null>(null);
    private userId: string | null = null;
    readonly generation$ = new BehaviorSubject(0);
    constructor() {
        try {
            const user = JSON.parse(sessionStorage.getItem('user_Data') || localStorage.getItem('user_Data') || 'null');
            this.setUser(user?.userId ?? null);
        } catch { this.setUser(null); }
    }
    get active(): ActiveWorkspace | null { return this.active$.value; }
    get id(): string | null { return this.id$.value; }
    get generation(): number { return this.generation$.value; }
    get globalRole(): Role | null { return this.globalRole$.value; }
    setUser(userId: string | null): void {
        if (this.userId === userId && userId) return;
        this.userId = userId;
        this.generation$.next(this.generation + 1);
        this.globalRole$.next(null);
        this.active$.next(null);
        let stored: string | null = null;
        try { if (userId) stored = localStorage.getItem(`iot.workspace.${userId}`); } catch { /* In-memory selection works. */ }
        this.id$.next(stored);
    }
    activate(workspace: ActiveWorkspace): void {
        this.id$.next(workspace.id);
        this.active$.next(workspace);
        try { if (this.userId) localStorage.setItem(`iot.workspace.${this.userId}`, workspace.id); } catch { /* In-memory selection works. */ }
    }
    setGlobalRole(role: Role): void { this.globalRole$.next(role); }
    /** Explicit tenant transition, after navigation/discard guards have accepted. */
    switchWorkspace(workspace: ActiveWorkspace): void {
        this.generation$.next(this.generation + 1);
        this.activate(workspace);
    }
    clear(): void { this.generation$.next(this.generation + 1); this.userId = null; this.globalRole$.next(null); this.active$.next(null); this.id$.next(null); }
}
