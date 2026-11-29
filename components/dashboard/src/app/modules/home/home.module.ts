import { NgModule } from '@angular/core';
import { CommonModule } from '@angular/common';
import { HomeComponent } from './home.component';
import { HomeRoutingModule } from './home-routing.module';
import { MaterialModule } from '../../shared/material.module';
import { ComponentsModule } from '../../shared/components/components.module';
import { I18nModule } from '../../shared/i18n/i18n.module';

@NgModule({
    declarations: [HomeComponent],
    exports: [HomeComponent],
    imports: [CommonModule, HomeRoutingModule, MaterialModule, ComponentsModule, I18nModule],
})
export class HomeModule {}
