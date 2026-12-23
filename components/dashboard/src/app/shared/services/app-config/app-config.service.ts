import { Injectable, Inject } from '@angular/core';
import { defaultsDeep } from 'lodash';
import { environment } from '../../../../environments/environment';

export interface IAppConfigInterface {
    APP_API_URL: string;
    APP_LOGIN_URL: string;
    APP_REGISTER_URL: string;
}

export function defaultAppConfig(_production = environment.production): IAppConfigInterface {
    // Development uses Angular's proxy; deployed builds use the ingress routes.
    return { APP_API_URL: '', APP_LOGIN_URL: '/login', APP_REGISTER_URL: '/register' };
}

@Injectable({ providedIn: 'root' })
export class AppConfigService {
    private readonly config: IAppConfigInterface;

    constructor(@Inject('app.config') appConfig: IAppConfigInterface) {
        this.config = defaultsDeep(appConfig, defaultAppConfig());
    }

    public get(key: string): string {
        return this.config[key];
    }
}
