import { Component, Input, OnChanges, OnDestroy } from '@angular/core';
import { Subscription } from 'rxjs';
import { WidgetExecutionsGQL, WidgetExecutionLogsGQL, WidgetExecutionsQuery } from '../../../shared/graphql/generated';
import { I18nService } from '../../../shared/i18n/i18n.service';
import { AuthService } from '../../../shared/services/auth/auth.service';

type Execution = WidgetExecutionsQuery['widgetExecutions']['data'][number];

@Component({ standalone: false, selector: 'app-widget-executions', templateUrl: './widget-executions.component.html' })
export class WidgetExecutionsComponent implements OnChanges, OnDestroy {
    @Input() widgetId = '';
    executions: Execution[] = [];
    selected: Execution | null = null;
    loading = false;
    error = false;
    logsLoading = false;
    logsError = false;
    logs = '';
    tailLines = 200;
    hasNext = false;
    total = 0;
    private cursor: string | null = null;
    private historyRequest?: Subscription;
    private logsRequest?: Subscription;

    constructor(private history: WidgetExecutionsGQL, private logQuery: WidgetExecutionLogsGQL, public i18n: I18nService, private auth: AuthService) {}
    get canReadLogs(): boolean { return this.auth.hasRole('OPERATOR'); }
    ngOnChanges(): void { this.refresh(); }
    ngOnDestroy(): void { this.historyRequest?.unsubscribe(); this.logsRequest?.unsubscribe(); }

    refresh(): void {
        this.logsRequest?.unsubscribe();
        this.selected = null;
        this.logs = '';
        this.logsLoading = false;
        this.cursor = null;
        this.executions = [];
        this.hasNext = false;
        this.total = 0;
        this.load(false);
    }

    load(append = true): void {
        if (!this.widgetId) return;
        this.historyRequest?.unsubscribe();
        this.loading = true;
        this.error = false;
        this.historyRequest = this.history.fetch({ variables: { widgetId: this.widgetId, first: 20, after: append ? this.cursor : null }, fetchPolicy: 'network-only' }).subscribe({
            next: ({ data }) => {
                const page = data.widgetExecutions;
                this.executions = append ? [...this.executions, ...page.data] : page.data;
                this.cursor = page.pageInfo.endCursor;
                this.hasNext = page.pageInfo.hasNextPage;
                this.total = page.totalCount;
                this.loading = false;
            },
            error: () => { this.error = true; this.loading = false; },
        });
    }

    select(execution: Execution): void { if (!this.canReadLogs) return; this.selected = execution; this.loadLogs(); }
    loadLogs(): void {
        if (!this.selected || !this.canReadLogs) return;
        this.logsRequest?.unsubscribe();
        this.logs = '';
        this.logsLoading = true;
        this.logsError = false;
        this.logsRequest = this.logQuery.fetch({ variables: { widgetId: this.widgetId, executionId: this.selected.id, tailLines: this.tailLines }, fetchPolicy: 'network-only' }).subscribe({
            next: ({ data }) => { this.logs = data.widgetExecutionLogs; this.logsLoading = false; },
            error: () => { this.logsError = true; this.logsLoading = false; },
        });
    }
}
