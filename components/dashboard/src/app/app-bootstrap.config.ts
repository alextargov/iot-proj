import { provideZoneChangeDetection } from '@angular/core';

// Angular 21 defaults to zoneless bootstrap, but this NgModule application still
// relies on Zone.js notifications for asynchronous RxJS/HTTP state updates.
export const appBootstrapOptions = {
    applicationProviders: [provideZoneChangeDetection()],
};
