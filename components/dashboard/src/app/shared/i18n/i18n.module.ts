import { DatePipe } from '@angular/common';
import { ChangeDetectorRef, NgModule, OnDestroy, Optional, Pipe, PipeTransform } from '@angular/core';
import { MatPaginatorIntl } from '@angular/material/paginator';
import { Subscription } from 'rxjs';
import { I18nService, TranslationParams } from './i18n.service';

@Pipe({ name: 't', standalone: false, pure: false })
export class TranslatePipe implements PipeTransform, OnDestroy {
    private readonly subscription: Subscription;
    constructor(private i18n: I18nService, @Optional() cdr?: ChangeDetectorRef) {
        this.subscription = i18n.locale$.subscribe(() => cdr?.markForCheck());
    }
    public transform(source: string | null | undefined, params?: TranslationParams): string {
        return this.i18n.translate(source ?? '', params);
    }
    public ngOnDestroy(): void { this.subscription.unsubscribe(); }
}

/** Dates follow the selected language, including in OnPush views. */
@Pipe({ name: 'localizedDate', standalone: false, pure: false })
export class LocalizedDatePipe implements PipeTransform, OnDestroy {
    private readonly subscription: Subscription;
    constructor(private i18n: I18nService, @Optional() cdr?: ChangeDetectorRef) {
        this.subscription = i18n.locale$.subscribe(() => cdr?.markForCheck());
    }
    public transform(value: string | number | Date | null | undefined, format = 'medium'): string | null {
        return new DatePipe(this.i18n.locale).transform(value, format);
    }
    public ngOnDestroy(): void { this.subscription.unsubscribe(); }
}

export function localizedPaginator(i18n: I18nService): MatPaginatorIntl {
    const intl = new MatPaginatorIntl();
    i18n.locale$.subscribe(() => {
        intl.itemsPerPageLabel = i18n.translate('Items per page');
        intl.nextPageLabel = i18n.translate('Next page');
        intl.previousPageLabel = i18n.translate('Previous page');
        intl.firstPageLabel = i18n.translate('First page');
        intl.lastPageLabel = i18n.translate('Last page');
        intl.getRangeLabel = (page, size, length) => `${length ? page * size + 1 : 0}–${Math.min((page + 1) * size, length)} ${i18n.translate('of')} ${length}`;
        intl.changes.next();
    });
    return intl;
}

@NgModule({ declarations: [TranslatePipe, LocalizedDatePipe], exports: [TranslatePipe, LocalizedDatePipe], providers: [
    { provide: MatPaginatorIntl, useFactory: localizedPaginator, deps: [I18nService] },
] })
export class I18nModule {}
