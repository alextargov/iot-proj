import { ChangeDetectionStrategy, ChangeDetectorRef, Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { GERMAN, I18nService } from './i18n.service';
import { I18nModule, LocalizedDatePipe, localizedPaginator, TranslatePipe } from './i18n.module';

@Component({ standalone: false, changeDetection: ChangeDetectionStrategy.OnPush,
    template: `{{ 'Save' | t }} {{ 'Device "{name}" duplicated' | t: {name: name} }} {{ date | localizedDate: 'MMMM' }}` })
class LocaleViewComponent {
    public name = 'Save {count} <device>';
    public date = new Date(2026, 2, 15);
}

describe('I18nService', () => {
    let previous: string | null;
    beforeEach(() => { previous = localStorage.getItem('iot.locale'); localStorage.removeItem('iot.locale'); });
    afterEach(() => { if (previous === null) localStorage.removeItem('iot.locale'); else localStorage.setItem('iot.locale', previous); document.documentElement.lang = 'en'; });
    it('persists German and translates shell and new flows', () => {
        const service = new I18nService(document);
        service.setLocale('de');
        expect(service.translate('Device groups')).toBe('Gerätegruppen');
        expect(service.translate('Execution history')).toBe('Ausführungsverlauf');
        expect(service.translate('Refresh')).toBe('Aktualisieren');
        expect(document.documentElement.lang).toBe('de');
        expect(new I18nService(document).locale).toBe('de');
    });
    it('updates the pipe and paginator without reloading', () => {
        const service = new I18nService(document);
        const pipe = new TranslatePipe(service);
        const paginator = localizedPaginator(service);
        expect(pipe.transform('Cancel')).toBe('Cancel');
        service.setLocale('de');
        expect(pipe.transform('Cancel')).toBe('Abbrechen');
        expect(paginator.nextPageLabel).toBe('Nächste Seite');
        expect(paginator.getRangeLabel(1, 10, 15)).toBe('11–15 von 15');
    });
    it('falls back verbatim for unknown text and prototype-like identifiers', () => {
        const service = new I18nService(document); service.setLocale('de');
        expect(service.translate('An untranslated legacy label')).toBe('An untranslated legacy label');
        expect(service.translate('toString')).toBe('toString');
        expect(service.translate('__proto__')).toBe('__proto__');
    });
    it('translates all legacy areas and keeps interpolation values verbatim', () => {
        const service = new I18nService(document); service.setLocale('de');
        for (const key of ['IoT device management', 'Widget logic', 'Automation Rules', 'Alert Rules', 'Data Models', 'My Profile', 'Create dashboard from template', 'Integration created', 'Device Information', 'Name is required']) {
            expect(service.translate(key)).not.toBe(key);
        }
        expect(service.message('Device "{name}" duplicated', { name: 'Save {count} <device>' }))
            .toBe('Gerät „Save {count} <device>“ dupliziert');
        service.setLocale('en');
        expect(service.message('Device "{name}" duplicated', { name: 'Save' })).toBe('Device "Save" duplicated');
    });
    it('validates every catalog translation and placeholder set', () => {
        const placeholders = (value: string) => [...value.matchAll(/\{(\w+)\}/g)].map(match => match[1]).sort();
        for (const [key, value] of Object.entries(GERMAN)) {
            expect(value.trim()).withContext(key).not.toBe('');
            expect(placeholders(value)).withContext(key).toEqual(placeholders(key));
        }
    });
    it('notifies OnPush views and releases the locale subscription on destroy', () => {
        const service = new I18nService(document);
        const cdr = jasmine.createSpyObj<ChangeDetectorRef>('cdr', ['markForCheck']);
        const pipe = new TranslatePipe(service, cdr);
        cdr.markForCheck.calls.reset();
        service.setLocale('de');
        expect(cdr.markForCheck).toHaveBeenCalledTimes(1);
        pipe.ngOnDestroy(); cdr.markForCheck.calls.reset();
        service.setLocale('en');
        expect(cdr.markForCheck).not.toHaveBeenCalled();
    });
    it('updates an existing OnPush view without reload and does not translate user names', () => {
        TestBed.configureTestingModule({ declarations: [LocaleViewComponent], imports: [I18nModule] });
        const fixture = TestBed.createComponent(LocaleViewComponent);
        const service = TestBed.inject(I18nService);
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('Save Device "Save {count} <device>" duplicated March');
        service.setLocale('de'); fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('Speichern Gerät „Save {count} <device>“ dupliziert März');
        service.setLocale('en'); fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('March');
        fixture.destroy();
    });
    it('uses the selected locale for dates and handles null dates', () => {
        const service = new I18nService(document);
        const pipe = new LocalizedDatePipe(service);
        const date = new Date(2026, 2, 15);
        expect(pipe.transform(date, 'MMMM')).toBe('March');
        service.setLocale('de');
        expect(pipe.transform(date, 'MMMM')).toBe('März');
        expect(pipe.transform(null)).toBeNull();
        pipe.ngOnDestroy();
    });
    it('defaults invalid saved locales to English and works when storage is unavailable', () => {
        localStorage.setItem('iot.locale', 'fr');
        expect(new I18nService(document).locale).toBe('en');
        const getItem = spyOn(Storage.prototype, 'getItem').and.throwError('Unavailable');
        const setItem = spyOn(Storage.prototype, 'setItem').and.throwError('Unavailable');
        const service = new I18nService(document);
        service.setLocale('de');
        expect(service.translate('Save')).toBe('Speichern');
        expect(document.documentElement.lang).toBe('de');
        getItem.and.callThrough(); setItem.and.callThrough();
    });
});
