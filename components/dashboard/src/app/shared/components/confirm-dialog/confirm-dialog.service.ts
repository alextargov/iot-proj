import { Injectable } from '@angular/core';
import { MatDialog } from '@angular/material/dialog';
import { Observable } from 'rxjs';
import { map } from 'rxjs/operators';
import {
    ConfirmDialogComponent,
    ConfirmDialogData,
} from './confirm-dialog.component';
import { I18nService } from '../../i18n/i18n.service';

@Injectable({ providedIn: 'root' })
export class ConfirmDialogService {
    constructor(private dialog: MatDialog, private i18n: I18nService) {}

    /** Opens a confirm dialog. Emits true when confirmed, false otherwise. */
    public open(data: ConfirmDialogData): Observable<boolean> {
        return this.dialog
            .open(ConfirmDialogComponent, {
                width: '420px',
                data,
                ariaLabel: this.i18n.translate(data.title, data.titleParams),
                autoFocus: data.requireTextConfirmation ? 'input' : 'button',
            })
            .afterClosed()
            .pipe(map((result) => result === true));
    }

    /** Convenience helper for destructive confirmations (warn-colored). */
    public confirmDelete(
        name: string,
        opts: Partial<ConfirmDialogData> = {}
    ): Observable<boolean> {
        return this.open({
            title: 'Delete "{name}"?',
            titleParams: { name },
            message: 'This action cannot be undone.',
            confirmText: 'Delete',
            confirmColor: 'warn',
            ...opts,
        });
    }
}
