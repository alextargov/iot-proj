import { Component, OnDestroy, OnInit } from '@angular/core';
import { Subscription } from 'rxjs';
import { AuditLogsGQL, AuditLogsQuery } from '../../../shared/graphql/generated';
import { I18nService } from '../../../shared/i18n/i18n.service';

type AuditEntry = AuditLogsQuery['auditLogs']['data'][number];
@Component({ standalone: false, selector: 'app-audit-log', templateUrl: './audit-log.component.html' })
export class AuditLogComponent implements OnInit, OnDestroy {
    entries: AuditEntry[] = [];
    loading = false;
    error = false;
    total = 0;
    page = 0;
    hasNext = false;
    actor = '';
    action = '';
    resourceType = '';
    resourceId = '';
    selected: AuditEntry | null = null;
    private cursors: (string | null)[] = [null];
    private request?: Subscription;

    constructor(private query: AuditLogsGQL, public i18n: I18nService) {}
    ngOnInit(): void { this.refresh(); }
    ngOnDestroy(): void { this.request?.unsubscribe(); }
    get filtered(): AuditEntry[] {
        const match = (value: unknown, filter: string) => !filter.trim() || String(value ?? '').toLowerCase().includes(filter.trim().toLowerCase());
        return this.entries.filter(e => match(e.userId, this.actor) && match(e.action, this.action) && match(e.resourceType, this.resourceType) && match(e.resourceId, this.resourceId));
    }
    refresh(): void { this.page = 0; this.cursors = [null]; this.load(); }
    applyFilters(): void { this.selected = null; }
    clear(): void { this.actor = this.action = this.resourceType = this.resourceId = ''; this.refresh(); }
    next(): void { if (this.hasNext && !this.loading) { this.page++; this.load(); } }
    previous(): void { if (this.page && !this.loading) { this.page--; this.load(); } }
    load(): void {
        this.request?.unsubscribe();
        this.loading = true;
        this.error = false;
        this.selected = null;
        this.entries = [];
        this.request = this.query.fetch({ variables: { first: 50, after: this.cursors[this.page] }, fetchPolicy: 'network-only' }).subscribe({
            next: ({ data }) => {
                const page = data.auditLogs;
                this.entries = page.data;
                this.total = page.totalCount;
                this.hasNext = page.pageInfo.hasNextPage;
                this.cursors[this.page + 1] = page.pageInfo.endCursor;
                this.loading = false;
            }, error: () => { this.error = true; this.loading = false; },
        });
    }
}
