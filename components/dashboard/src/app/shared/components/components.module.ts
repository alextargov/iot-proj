import { NgModule } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule, ReactiveFormsModule } from '@angular/forms';
import { MatIconModule } from '@angular/material/icon';
import { MatToolbarModule } from '@angular/material/toolbar';
import { NgxBlocklyComponent1 } from './ngx-blockly/ngx-blockly.component';
import { MaterialModule } from '../material.module';
import { ContentHeaderComponent } from './content-header/content-header.component';

import 'blockly/blocks';
import { BlocklyModule } from '../blockly';
import { LoginDialogComponent } from './login/login-dialog.component';
import { SchemaNodeEditorComponent } from './schema-node-editor/schema-node-editor.component';
import { CoreModule } from '../../core/core.module';
import { DeviceStatusPipe, WidgetStatusPipe, StatusConfigPipe } from '../pipes/status.pipe';
import { ConfirmDialogComponent } from './confirm-dialog/confirm-dialog.component';
import { PromptDialogComponent } from './prompt-dialog/prompt-dialog.component';
import { TemplatePickerDialogComponent } from './template-picker-dialog/template-picker-dialog.component';
import { EmptyStateComponent } from './empty-state/empty-state.component';
import { LoadingStateComponent } from './loading-state/loading-state.component';
import { ErrorStateComponent } from './error-state/error-state.component';
import { ConnectionStatusComponent } from './connection-status/connection-status.component';
import { SkeletonComponent } from './skeleton/skeleton.component';
import { I18nModule } from '../i18n/i18n.module';

@NgModule({
    imports: [
        CommonModule,
        I18nModule,
        FormsModule,
        MatIconModule,
        MatToolbarModule,
        MaterialModule,
        BlocklyModule,
        ReactiveFormsModule,
        CoreModule,
    ],
    declarations: [
        NgxBlocklyComponent1,
        ContentHeaderComponent,
        LoginDialogComponent,
        SchemaNodeEditorComponent,
        DeviceStatusPipe,
        WidgetStatusPipe,
        StatusConfigPipe,
        ConfirmDialogComponent,
        PromptDialogComponent,
        TemplatePickerDialogComponent,
        EmptyStateComponent,
        LoadingStateComponent,
        ErrorStateComponent,
        ConnectionStatusComponent,
        SkeletonComponent,
    ],
    exports: [
        CommonModule,
        NgxBlocklyComponent1,
        ContentHeaderComponent,
        LoginDialogComponent,
        SchemaNodeEditorComponent,
        DeviceStatusPipe,
        WidgetStatusPipe,
        StatusConfigPipe,
        ConfirmDialogComponent,
        PromptDialogComponent,
        TemplatePickerDialogComponent,
        EmptyStateComponent,
        LoadingStateComponent,
        ErrorStateComponent,
        ConnectionStatusComponent,
        SkeletonComponent,
    ],
})
export class ComponentsModule {}
