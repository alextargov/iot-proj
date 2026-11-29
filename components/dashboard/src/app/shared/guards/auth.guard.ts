import { Injectable } from '@angular/core';
import {
    Router,
    CanActivate,
    ActivatedRouteSnapshot,
    RouterStateSnapshot,
} from '@angular/router';
import { AuthService } from '../services/auth/auth.service';
import { WorkspaceService } from '../services/workspace/workspace.service';
import { catchError, map, of } from 'rxjs';

@Injectable({ providedIn: 'root' })
export class AuthGuard implements CanActivate {
    constructor(private router: Router, private authService: AuthService, private workspaces: WorkspaceService) {}

    canActivate(route: ActivatedRouteSnapshot, state: RouterStateSnapshot) {
        const isLoggedIn = this.authService.isLoggedIn();
        if (isLoggedIn) {
            const userId = this.authService.getCurrentUser()?.userId;
            if (!userId) return this.router.createUrlTree(['/login']);
            const request = this.workspaces.load(userId);
            const generation = this.workspaces.sessionGeneration;
            return request.pipe(map(() => true), catchError(() => {
                this.workspaces.rememberNavigation(state.url, generation);
                return of(false);
            }));
        }

        // not logged in so redirect to login page with the return url
        this.router.navigate(['/login']);
        return false;
    }
}
