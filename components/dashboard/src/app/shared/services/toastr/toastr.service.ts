import { ToastrService as ToasterSvc } from 'ngx-toastr';
import { Injectable } from '@angular/core';
import { I18nService, TranslationParams } from '../../i18n/i18n.service';

@Injectable({ providedIn: 'root' })
export class ToastrService {
    constructor(private toastr: ToasterSvc, private i18n: I18nService) {}

    public showSuccess(msg: string, title?: string, params?: TranslationParams) {
        this.toastr.success(this.i18n.translate(msg, params), title ? this.i18n.translate(title) : undefined);
    }

    public showError(msg: string, title?: string, params?: TranslationParams) {
        this.toastr.error(this.i18n.translate(msg, params), title ? this.i18n.translate(title) : undefined);
    }

    public showInfo(msg: string, title?: string, params?: TranslationParams) {
        this.toastr.info(this.i18n.translate(msg, params), title ? this.i18n.translate(title) : undefined);
    }

    public showWarning(msg: string, title?: string, params?: TranslationParams) {
        this.toastr.warning(this.i18n.translate(msg, params), title ? this.i18n.translate(title) : undefined);
    }
}
