import { NgModule } from '@angular/core';

import { ComponentsModule } from './components/components.module';
import { ServicesModule } from './services/services.module';
import { GraphQLModule } from './graphql/graphql.module';
import { I18nModule } from './i18n/i18n.module';

@NgModule({
    imports: [ComponentsModule, ServicesModule, GraphQLModule, I18nModule],
    exports: [ComponentsModule, ServicesModule, GraphQLModule, I18nModule],
})
export class SharedModule {}
