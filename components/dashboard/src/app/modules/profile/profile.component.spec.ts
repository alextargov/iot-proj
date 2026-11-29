import { ComponentFixture, TestBed } from '@angular/core/testing';
import { NoopAnimationsModule } from '@angular/platform-browser/animations';
import { of, throwError } from 'rxjs';

import { ProfileComponent } from './profile.component';
import { ComponentsModule } from '../../shared/components/components.module';
import { MaterialModule } from '../../shared/material.module';
import { I18nModule } from '../../shared/i18n/i18n.module';
import { MeGQL, Role } from '../../shared/graphql/generated';
import { AuthService } from '../../shared/services/auth/auth.service';
import { ThemeService } from '../../shared/services/theme/theme.service';

describe('ProfileComponent', () => {
    let component: ProfileComponent;
    let fixture: ComponentFixture<ProfileComponent>;
    let meQuery: jasmine.SpyObj<MeGQL>;
    let theme: { current: 'light'; set: jasmine.Spy };

    beforeEach(async () => {
        meQuery = jasmine.createSpyObj('MeGQL', ['fetch']);
        meQuery.fetch.and.returnValue(of({ data: { me: { id: 'user-1', username: 'profile-user', role: Role.Viewer, createdAt: null } } } as any));
        theme = { current: 'light', set: jasmine.createSpy('setTheme') };
        await TestBed.configureTestingModule({
            declarations: [ProfileComponent],
            imports: [ComponentsModule, MaterialModule, I18nModule, NoopAnimationsModule],
            providers: [
                { provide: MeGQL, useValue: meQuery },
                { provide: AuthService, useValue: { isLoggedIn: () => true } },
                { provide: ThemeService, useValue: theme },
            ],
            teardown: { destroyAfterEach: false },
        }).compileComponents();
    });

    beforeEach(() => {
        fixture = TestBed.createComponent(ProfileComponent);
        component = fixture.componentInstance;
        fixture.detectChanges();
    });

    it('should create', () => {
        expect(component).toBeTruthy();
        expect(meQuery.fetch).toHaveBeenCalledWith({ fetchPolicy: 'network-only' });
        expect(fixture.nativeElement.textContent).toContain('profile-user');
        expect(fixture.nativeElement.textContent).toContain('user-1');
    });

    it('saves preference changes through the theme service', () => {
        component.onDarkModeToggle(true);
        expect(theme.set).toHaveBeenCalledWith('dark');
    });

    it('shows the real retry state for a server failure', () => {
        meQuery.fetch.and.returnValue(throwError(() => ({ status: 500 })));
        component.load();
        fixture.detectChanges();
        expect(component.loadError).toBeTrue();
        expect(fixture.nativeElement.querySelector('app-error-state button')).toBeTruthy();
    });
});
