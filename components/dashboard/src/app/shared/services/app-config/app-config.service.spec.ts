import { AppConfigService, defaultAppConfig } from './app-config.service';

describe('API configuration', () => {
    it('uses same-origin authentication endpoints in production', () => {
        expect(defaultAppConfig(true)).toEqual({ APP_API_URL: '', APP_LOGIN_URL: '/login', APP_REGISTER_URL: '/register' });
    });

    it('uses same-origin authentication endpoints through the development proxy', () => {
        expect(defaultAppConfig(false)).toEqual({ APP_API_URL: '', APP_LOGIN_URL: '/login', APP_REGISTER_URL: '/register' });
    });

    it('retains explicit deployment overrides', () => {
        const config = new AppConfigService({ APP_API_URL: 'https://api.example.test', APP_LOGIN_URL: '/login', APP_REGISTER_URL: '/register' });
        expect(config.get('APP_API_URL')).toBe('https://api.example.test');
    });
});
