import {
    ChangeDetectionStrategy,
    ChangeDetectorRef,
    Component,
    OnDestroy,
    OnInit,
} from '@angular/core';
import { Subject, fromEvent, merge, timer } from 'rxjs';
import { filter, finalize, takeUntil } from 'rxjs/operators';
import {
    DashboardOverview,
    DashboardService,
} from '../../shared/services/dashboard/dashboard.service';
import { DeviceService } from '../../shared/services/device/device.service';
import {
    DeviceInfoFragment,
    DeviceStatus,
    WidgetInfoFragment,
    WidgetStatus,
} from '../../shared/graphql/generated';
import { AuthService } from '../../shared/services/auth/auth.service';
import { WorkspaceContextService } from '../../shared/services/workspace/workspace-context.service';
import {
    getDeviceStatusConfig,
    StatusConfig,
} from '../../shared/utils/status-config.utils';

/** How often to re-poll widget/alert counts (device counts update live via
 *  the status subscription). Paused while the tab is hidden. */
const REFRESH_INTERVAL_MS = 30_000;

@Component({
    standalone: false,
    selector: 'app-home',
    templateUrl: './home.component.html',
    styleUrls: ['./home.component.scss'],
    changeDetection: ChangeDetectionStrategy.OnPush,
})
export class HomeComponent implements OnInit, OnDestroy {
    public overview: DashboardOverview | null = null;
    /** True only until the first payload arrives — drives the skeletons.
     *  Background refreshes keep the previous numbers on screen. */
    public isInitialLoading = true;
    public error: string | null = null;
    public lastUpdated: Date | null = null;
    public isRefreshing = false;
    public refreshFailed = false;
    public readonly widgetStatus = WidgetStatus;
    public readonly retryOverview = () => this.refresh();

    private readonly destroy$ = new Subject<void>();

    constructor(
        private readonly dashboardService: DashboardService,
        private readonly deviceService: DeviceService,
        private readonly cdr: ChangeDetectorRef,
        private readonly authService: AuthService,
        public readonly workspaceContext: WorkspaceContextService
    ) {}

    public ngOnInit(): void {
        this.load(true);
        this.startAutoRefresh();
        this.subscribeToDeviceStatus();
    }

    public ngOnDestroy(): void {
        this.destroy$.next();
        this.destroy$.complete();
    }

    /** Top devices by most-recent update, for the "Recent devices" panel. */
    public get recentDevices(): DeviceInfoFragment[] {
        const devices = this.overview?.devices ?? [];
        return [...devices]
            .sort(
                (a, b) =>
                    this.timeOf(b.updatedAt ?? b.createdAt) -
                    this.timeOf(a.updatedAt ?? a.createdAt)
            )
            .slice(0, 4);
    }

    public get canWrite(): boolean {
        return this.authService.hasRole('OPERATOR');
    }

    public get issueCount(): number {
        const stats = this.overview?.stats.devices;
        return stats ? stats.error + stats.unreachable : 0;
    }

    public get attentionDevices(): DeviceInfoFragment[] {
        const priority: Partial<Record<DeviceStatus, number>> = {
            [DeviceStatus.Error]: 0,
            [DeviceStatus.Unreachable]: 1,
        };
        return [...(this.overview?.devices ?? [])]
            .filter((device) => device.status in priority)
            .sort(
                (a, b) =>
                    priority[a.status]! - priority[b.status]! ||
                    a.name.localeCompare(b.name)
            )
            .slice(0, 4);
    }

    public get recentWidgets(): WidgetInfoFragment[] {
        return [...(this.overview?.widgets ?? [])]
            .sort(
                (a, b) =>
                    this.timeOf(b.updatedAt ?? b.createdAt) -
                    this.timeOf(a.updatedAt ?? a.createdAt)
            )
            .slice(0, 3);
    }

    public get activeDevicePercent(): number {
        const stats = this.overview?.stats.devices;
        return stats?.total
            ? Math.round((stats.active / stats.total) * 100)
            : 0;
    }

    public deviceShare(count: number): number {
        const total = this.overview?.stats.devices.total ?? 0;
        return total ? (count / total) * 100 : 0;
    }

    private timeOf(value: unknown): number {
        if (!value) {
            return 0;
        }
        const t = new Date(value as string | number).getTime();
        return Number.isNaN(t) ? 0 : t;
    }

    private load(initial: boolean): void {
        if (this.isRefreshing) return;
        this.isRefreshing = true;
        if (initial) {
            this.isInitialLoading = true;
        }
        this.error = null;
        this.cdr.markForCheck();

        this.dashboardService
            .getOverview()
            .pipe(
                takeUntil(this.destroy$),
                finalize(() => {
                    this.isRefreshing = false;
                    this.isInitialLoading = false;
                    this.cdr.markForCheck();
                })
            )
            .subscribe({
                next: (overview) => {
                    this.overview = overview;
                    this.isInitialLoading = false;
                    this.lastUpdated = new Date();
                    this.refreshFailed = false;
                    this.cdr.markForCheck();
                },
                error: () => {
                    this.refreshFailed = true;
                    if (!this.overview) {
                        this.error =
                            'Failed to load dashboard data. Please try again.';
                    }
                    this.isInitialLoading = false;
                    this.cdr.markForCheck();
                },
            });
    }

    /** Re-poll on an interval, but only while the tab is visible. Switching
     *  back to the tab triggers an immediate refresh. */
    private startAutoRefresh(): void {
        const visibility$ = fromEvent(document, 'visibilitychange');

        merge(timer(REFRESH_INTERVAL_MS, REFRESH_INTERVAL_MS), visibility$)
            .pipe(
                filter(() => document.visibilityState === 'visible'),
                takeUntil(this.destroy$)
            )
            .subscribe(() => this.load(false));
    }

    /** Device status changes arrive live; patch the in-memory list and let the
     *  card counts recompute without a round-trip. */
    private subscribeToDeviceStatus(): void {
        this.deviceService
            .subscribeToDeviceStatus()
            .pipe(takeUntil(this.destroy$))
            .subscribe({
                next: (event) => {
                    if (!this.overview) {
                        return;
                    }
                    const devices = this.overview.devices.map((d) =>
                        d.id === event.deviceId
                            ? { ...d, status: event.status }
                            : d
                    );
                    this.overview = {
                        ...this.overview,
                        devices,
                        stats: {
                            ...this.overview.stats,
                            devices: this.dashboardService.deviceStats(devices),
                        },
                    };
                    // A device event does not make widget/alert counts fresh.
                    this.cdr.markForCheck();
                },
                error: () => {
                    /* non-fatal; polling still refreshes counts */
                },
            });
    }

    public refresh(): void {
        this.load(this.overview === null);
    }

    public statusConfig(status: string): StatusConfig {
        return getDeviceStatusConfig(status);
    }
}
