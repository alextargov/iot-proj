import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { NoopAnimationsModule } from '@angular/platform-browser/animations';
import { Router } from '@angular/router';
import { Subject } from 'rxjs';

import { LoginComponent } from './login.component';
import { CoreModule } from '../../core/core.module';
import { MaterialModule } from '../../shared/material.module';
import { I18nModule } from '../../shared/i18n/i18n.module';
import { AuthService } from '../../shared/services/auth/auth.service';
import { EventBusService } from '../../shared/services/eventbus/eventbus.service';
import { ToastrService } from '../../shared/services/toastr/toastr.service';

describe('LoginComponent zoneless response handling', () => {
    let fixture: ComponentFixture<LoginComponent>;
    let response: Subject<any>;
    let auth: jasmine.SpyObj<AuthService>;
    let toast: jasmine.SpyObj<ToastrService>;
    let events: jasmine.SpyObj<EventBusService>;
    let router: jasmine.SpyObj<Router>;
    let submit: HTMLButtonElement;

    beforeEach(async () => {
        response = new Subject();
        auth = jasmine.createSpyObj('auth', ['loginUser']);
        auth.loginUser.and.returnValue(response);
        toast = jasmine.createSpyObj('toast', ['showError']);
        events = jasmine.createSpyObj('events', ['emit']);
        router = jasmine.createSpyObj('router', ['navigate']);
        router.navigate.and.resolveTo(true);
        await TestBed.configureTestingModule({
            declarations: [LoginComponent],
            imports: [CoreModule, MaterialModule, I18nModule, NoopAnimationsModule],
            providers: [
                provideZonelessChangeDetection(),
                { provide: AuthService, useValue: auth },
                { provide: EventBusService, useValue: events },
                { provide: ToastrService, useValue: toast },
                { provide: Router, useValue: router },
            ],
        }).compileComponents();
        fixture = TestBed.createComponent(LoginComponent);
        await fixture.whenStable();
        submit = fixture.nativeElement.querySelector('button[type="submit"]');
    });

    async function startLogin(): Promise<void> {
        for (const [name, value] of [['username', 'synthetic-user'], ['password', 'synthetic-password']]) {
            const input: HTMLInputElement = fixture.nativeElement.querySelector(`[formControlName="${name}"]`);
            input.value = value;
            input.dispatchEvent(new Event('input', { bubbles: true }));
        }
        await fixture.whenStable();
        expect(submit.disabled).toBeFalse();
        submit.click();
        await fixture.whenStable();
        expect(submit.disabled).toBeTrue();
        expect(fixture.nativeElement.querySelector('mat-spinner')).toBeTruthy();
        expect(auth.loginUser).toHaveBeenCalledOnceWith('synthetic-user', 'synthetic-password');
    }

    for (const status of [401, 403, 500]) {
        it(`clears loading and allows retry after an asynchronous ${status} response without forced change detection`, async () => {
            await startLogin();
            response.error({ status });
            // No detectChanges: an async response must notify zoneless Angular.
            await fixture.whenStable();
            expect(submit.disabled).toBeFalse();
            expect(fixture.nativeElement.querySelector('mat-spinner')).toBeNull();
            expect(() => fixture.checkNoChanges()).not.toThrow();
            expect(toast.showError).toHaveBeenCalledOnceWith(status === 500
                ? 'Could not sign in. Please try again.' : 'Invalid username or password');
            expect(events.emit).not.toHaveBeenCalled();
            expect(router.navigate).not.toHaveBeenCalled();

            const retry = new Subject<any>();
            auth.loginUser.and.returnValue(retry);
            submit.click();
            await fixture.whenStable();
            expect(auth.loginUser).toHaveBeenCalledTimes(2);
            expect(submit.disabled).toBeTrue();
            retry.complete();
        });
    }

    it('renders the success state and navigates only once', async () => {
        await startLogin();
        fixture.componentInstance.onSubmit();
        expect(auth.loginUser).toHaveBeenCalledTimes(1);
        response.next({ id: 'synthetic-user' });
        response.complete();
        await fixture.whenStable();
        expect(submit.disabled).toBeFalse();
        expect(fixture.nativeElement.querySelector('mat-spinner')).toBeNull();
        expect(() => fixture.checkNoChanges()).not.toThrow();
        expect(events.emit).toHaveBeenCalledOnceWith('onLoginChange', {});
        expect(router.navigate).toHaveBeenCalledOnceWith(['/dashboard']);
        expect(toast.showError).not.toHaveBeenCalled();
    });

    it('does not submit invalid credentials', () => {
        expect(submit.disabled).toBeTrue();
        fixture.componentInstance.onSubmit();
        expect(auth.loginUser).not.toHaveBeenCalled();
    });
});
