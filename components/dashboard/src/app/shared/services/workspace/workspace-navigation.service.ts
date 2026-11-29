import { Injectable } from '@angular/core';

/** Browser boundary kept injectable so guard/cancellation tests never reload. */
@Injectable({ providedIn: 'root' })
export class WorkspaceNavigationService {
    reload(): void { window.location.assign('/home'); }
}
