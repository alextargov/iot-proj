import { NgModule } from '@angular/core';
import { BrowserModule } from '@angular/platform-browser';
import { ErrorHandler } from '@angular/core';
import { AppRoutingModule } from './app-routing.module';
import { AppComponent } from './app.component';
import { BrowserAnimationsModule } from '@angular/platform-browser/animations';
import { ComponentsModule } from './shared/components/components.module';
import { MaterialModule } from './shared/material.module';
import { CoreModule } from './core/core.module';
import { GlobalErrorHandler } from './core/error-handler/global-error-handler';

import { SharedModule } from './shared/shared.module';
import { HttpClientModule } from '@angular/common/http';
import { MonacoEditorModule } from 'ngx-monaco-editor-v2';
import { provideCharts, withDefaultRegisterables } from 'ng2-charts';

@NgModule({
    declarations: [AppComponent],
    imports: [
        BrowserModule,
        AppRoutingModule,
        HttpClientModule,

        SharedModule,
        CoreModule,
        BrowserAnimationsModule,
        ComponentsModule,
        MaterialModule,

        MonacoEditorModule.forRoot({
            baseUrl: '/assets/monaco-editor/min/vs',
        }),
    ],
    providers: [
        // Shared by all lazy-loaded chart views, regardless of navigation order.
        provideCharts(withDefaultRegisterables()),
        {
            provide: 'app.config',
            // tslint:disable-next-line no-string-literal
            useFactory: () => window['_env_'],
        },
        {
            provide: ErrorHandler,
            useClass: GlobalErrorHandler,
        },
    ],
    exports: [],
    bootstrap: [AppComponent],
})
export class AppModule {}
