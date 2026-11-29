import { ComponentFixture, TestBed } from '@angular/core/testing';
import { NoopAnimationsModule } from '@angular/platform-browser/animations';

import { ContentHeaderComponent } from './content-header.component';
import { MaterialModule } from '../../material.module';
import { I18nModule } from '../../i18n/i18n.module';
import { I18nService } from '../../i18n/i18n.service';

describe('ContentHeaderComponent', () => {
    let component: ContentHeaderComponent;
    let fixture: ComponentFixture<ContentHeaderComponent>;
    let action: jasmine.Spy;
    let previousLocale: string | null;

    beforeEach(async () => {
        previousLocale = localStorage.getItem('iot.locale');
        action = jasmine.createSpy('headerAction');
        await TestBed.configureTestingModule({
            declarations: [ContentHeaderComponent],
            imports: [MaterialModule, I18nModule, NoopAnimationsModule],
            teardown: { destroyAfterEach: false },
        }).compileComponents();
        TestBed.inject(I18nService).setLocale('en');
    });

    beforeEach(() => {
        fixture = TestBed.createComponent(ContentHeaderComponent);
        component = fixture.componentInstance;
        fixture.componentRef.setInput('title', 'Devices');
        fixture.componentRef.setInput('buttons', [{ text: 'Create device', action, icon: 'add', color: 'primary' }]);
        fixture.detectChanges();
    });

    afterEach(() => {
        if (previousLocale === null) localStorage.removeItem('iot.locale');
        else localStorage.setItem('iot.locale', previousLocale);
        document.documentElement.lang = previousLocale === 'de' ? 'de' : 'en';
    });

    it('should create', () => {
        expect(component).toBeTruthy();
        expect(fixture.nativeElement.querySelector('h1').textContent).toContain('Devices');
    });

    it('executes the rendered action button', () => {
        fixture.nativeElement.querySelector('button').click();
        expect(action).toHaveBeenCalledTimes(1);
    });

    it('updates the real toolbar heading and button when the locale changes', () => {
        TestBed.inject(I18nService).setLocale('de');
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('h1').textContent).toContain('Geräte');
        expect(fixture.nativeElement.querySelector('button').textContent).toContain('Gerät erstellen');
    });
});
