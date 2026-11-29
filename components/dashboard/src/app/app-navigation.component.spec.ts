import { AppComponent } from './app.component';

describe('SPA skip navigation', () => {
    let target: HTMLElement;

    afterEach(() => target?.remove());

    it('focuses the current main content without changing the URL or navigating', () => {
        target = document.createElement('main');
        target.id = 'main-content';
        document.body.appendChild(target);
        const router = jasmine.createSpyObj('Router', ['navigate', 'navigateByUrl']);
        const app = new AppComponent({} as any, {} as any, {} as any, {} as any, router,
            {} as any, {} as any, {} as any, {} as any, {} as any, {} as any,
            {} as any, {} as any, document);
        const url = window.location.href;

        app.skipToMainContent();

        expect(document.activeElement).toBe(target);
        expect(target.getAttribute('tabindex')).toBe('-1');
        expect(window.location.href).toBe(url);
        expect(router.navigate).not.toHaveBeenCalled();
        expect(router.navigateByUrl).not.toHaveBeenCalled();
    });
});
