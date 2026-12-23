import { BreakpointObserver } from '@angular/cdk/layout';
import { Component, HostListener, Inject } from '@angular/core';
import { DOCUMENT } from '@angular/common';
import { Title } from '@angular/platform-browser';
import { NavigationEnd, Router } from '@angular/router';
import { UntilDestroy, untilDestroyed } from '@ngneat/until-destroy';
import { delay, filter, map } from 'rxjs';
import { MatDialog } from '@angular/material/dialog';
import { AuthService, Role } from './shared/services/auth/auth.service';
import { EventBusService } from './shared/services/eventbus/eventbus.service';
import { DashboardLayoutService } from './shared/services/dashboard-layout/dashboard-layout.service';
import { DashboardLayoutInfoFragment } from './shared/graphql/generated';
import { ThemeService, ThemeMode } from './shared/services/theme/theme.service';
import { ConfirmDialogService } from './shared/components/confirm-dialog/confirm-dialog.service';
import { ToastrService } from './shared/services/toastr/toastr.service';
import { PromptDialogComponent } from './shared/components/prompt-dialog/prompt-dialog.component';
import { TemplatePickerDialogComponent } from './shared/components/template-picker-dialog/template-picker-dialog.component';
import { DashboardTemplate } from './shared/templates/dashboard-templates';
import { concat } from 'rxjs';
import { toArray } from 'rxjs/operators';
import { I18nService, AppLocale } from './shared/i18n/i18n.service';
import { WorkspaceService } from './shared/services/workspace/workspace.service';
import { WorkspaceContextService, ActiveWorkspace } from './shared/services/workspace/workspace-context.service';
import { NgModel } from '@angular/forms';

@UntilDestroy()
@Component({
    standalone: false,
    selector: 'app-root',
    templateUrl: './app.component.html',
    styleUrls: ['./app.component.scss'],
})
export class AppComponent {
    title = 'dashboard';
    public isLoggedIn: boolean = false;
    public currentUsername: string | null = null;
    public currentUserRole: Role | null = null;
    public dashboardLayouts: DashboardLayoutInfoFragment[] = [];
    public isDashboardsExpanded: boolean = false;
    public currentDashboardId: string | null = null;
    public workspaces: ActiveWorkspace[] = [];
    public workspaceLoading = false;
    public workspaceError = false;

    /** True on small viewports — sidebar becomes a slide-in overlay. */
    public isHandset = false;
    /** Whether the overlay sidebar is currently open (handset only). */
    public sidebarOpen = false;
    /** When the dashboard is in kiosk mode, hide the global chrome. */
    public isKiosk = false;
    public navigationTitle = 'Overview';

    constructor(
        private authService: AuthService,
        private eventBusService: EventBusService,
        private dashboardLayoutService: DashboardLayoutService,
        private observer: BreakpointObserver,
        private router: Router,
        private dialog: MatDialog,
        private themeService: ThemeService,
        private confirm: ConfirmDialogService,
        private toast: ToastrService,
        public i18n: I18nService,
        public workspaceContext: WorkspaceContextService,
        private workspaceService: WorkspaceService,
        private pageTitle: Title,
        @Inject(DOCUMENT) private document: Document
    ) {}

    public get theme(): ThemeMode {
        return this.themeService.current;
    }

    public toggleTheme(): void {
        this.themeService.toggle();
    }

    public toggleSidebar(): void {
        this.sidebarOpen = !this.sidebarOpen;
    }

    @HostListener('document:keydown.escape')
    public dismissNavigation(): void {
        if (this.isHandset && this.sidebarOpen) {
            this.sidebarOpen = false;
            this.document.querySelector<HTMLButtonElement>('.app__menu-toggle')?.focus();
        }
    }

    public setLocale(locale: AppLocale): void { this.i18n.setLocale(locale); }
    public async selectWorkspace(id: string, selection?: NgModel): Promise<void> {
        if (id === this.workspaceContext.active?.id) return;
        this.workspaceLoading = true;
        try { await this.workspaceService.select(id); }
        catch { this.workspaceError = true; }
        finally {
            this.workspaceLoading = false;
            // A cancelled navigation leaves the model unchanged, so explicitly
            // restore the select's view value rather than showing the rejected id.
            selection?.control.setValue(this.workspaceContext.id, { emitEvent: false });
        }
    }
    public loadWorkspaces(): void {
        const userId = this.authService.getCurrentUser()?.userId;
        if (!userId) return;
        this.workspaceLoading = true; this.workspaceError = false;
        this.workspaceService.load(userId).pipe(untilDestroyed(this)).subscribe({
            next: workspaces => {
                this.workspaces = workspaces; this.workspaceLoading = false; this.refreshUser(); this.loadDashboardLayouts();
                void this.workspaceService.retryNavigation();
            },
            error: () => { this.workspaceError = true; this.workspaceLoading = false; },
        });
    }

    public skipToMainContent(): void {
        const target = this.document.getElementById('main-content');
        if (target) {
            target.setAttribute('tabindex', '-1');
            target.focus();
        }
    }

    private updatePageTitle(focus = false): void {
        const path = this.router.url.split('?')[0].split('/').filter(Boolean);
        const titles: Record<string, string> = { home: 'Home', dashboard: 'Dashboards', devices: 'Devices', widgets: 'Widgets', datamodel: 'Data model', profile: 'Profile', alerts: 'Alerts', rules: 'Rules', integrations: 'Integrations', admin: 'Administration', login: 'Login', groups: 'Device groups', simulators: 'Device simulators', discovery: 'Discovery candidates' };
        const source = titles[path[0] === 'device-tools' ? path[1] : path[0]] ?? 'IoT Platform';
        this.navigationTitle = source === 'Home' ? 'Overview' : source;
        this.pageTitle.setTitle(`${this.i18n.translate(source)} · IoT Platform`);
        if (focus) requestAnimationFrame(() => {
            const target = this.document.querySelector<HTMLElement>('#main-content h1') ?? this.document.querySelector<HTMLElement>('#main-content');
            if (target) { target.setAttribute('tabindex', '-1'); target.focus({ preventScroll: true }); }
        });
    }

    public closeSidebarOnHandset(): void {
        if (this.isHandset) {
            this.sidebarOpen = false;
        }
    }

    ngOnInit(): void {
        this.workspaceService.workspaces$.pipe(untilDestroyed(this)).subscribe(workspaces => this.workspaces = workspaces);
        this.workspaceService.invalidated$.pipe(untilDestroyed(this)).subscribe(() => this.loadWorkspaces());
        this.workspaceService.loadError$.pipe(untilDestroyed(this)).subscribe(error => this.workspaceError = error);
        this.isLoggedIn = this.authService.isLoggedIn();
        this.refreshUser();

        if (this.isLoggedIn) {
            this.loadWorkspaces();
        }

        this.eventBusService.on('onLoginChange').subscribe({
            next: () => {
                this.isLoggedIn = this.authService.isLoggedIn();
                this.refreshUser();
                if (this.isLoggedIn) {
                    this.loadWorkspaces();
                } else {
                    this.dashboardLayouts = [];
                }
            },
        });

        this.i18n.locale$.pipe(untilDestroyed(this)).subscribe(() => this.updatePageTitle());
        this.workspaceContext.active$.pipe(untilDestroyed(this)).subscribe(() => this.refreshUser());

        // Listen for dashboard changes
        this.eventBusService.on('onDashboardChange').subscribe({
            next: () => {
                this.loadDashboardLayouts();
            },
        });

        // Hide the global chrome while the dashboard is in kiosk mode.
        this.eventBusService.on('kiosk:changed').subscribe({
            next: ({ active }) => {
                this.isKiosk = active;
            },
        });
    }

    private refreshUser(): void {
        this.currentUsername = this.authService.getCurrentUsername();
        this.currentUserRole = this.workspaceContext.active?.role ?? null;
    }

    /** Whether the current user may perform write operations (OPERATOR+). */
    public get canWrite(): boolean {
        return this.authService.hasRole('OPERATOR');
    }

    /** Whether the current user is an ADMIN (gates the Admin nav entry). */
    public get isAdmin(): boolean {
        return this.authService.hasRole('ADMIN') || this.authService.hasGlobalRole('ADMIN');
    }

    private loadDashboardLayouts(): void {
        this.dashboardLayoutService.getLayouts().subscribe({
            next: (layouts) => {
                this.dashboardLayouts = layouts;
            },
            error: (err) => console.error('Failed to load dashboard layouts:', err),
        });
    }

    public navigateToDashboard(layoutId: string): void {
        this.currentDashboardId = layoutId;
        this.router.navigate(['/dashboard'], { queryParams: { id: layoutId } });
    }

    public onDashboardsExpanded(): void {
        this.isDashboardsExpanded = true;
        // Navigate to default dashboard when expanding
        const defaultLayout = this.dashboardLayouts.find((l) => l.isDefault);
        if (defaultLayout) {
            this.navigateToDashboard(defaultLayout.id);
        } else if (this.dashboardLayouts.length > 0) {
            this.navigateToDashboard(this.dashboardLayouts[0].id);
        }
    }

    public createNewDashboard(): void {
        const dialogRef = this.dialog.open(TemplatePickerDialogComponent, {
            width: '560px',
        });

        dialogRef.afterClosed().subscribe((template: DashboardTemplate | undefined) => {
            if (!template) {
                return;
            }
            this.createDashboardFromTemplate(template);
        });
    }

    private createDashboardFromTemplate(template: DashboardTemplate): void {
        this.dashboardLayoutService
            .createLayout({
                name: template.id === 'blank' ? 'New Dashboard' : template.name,
                isDefault: this.dashboardLayouts.length === 0,
            })
            .subscribe({
                next: (layout) => {
                    this.dashboardLayouts = [...this.dashboardLayouts, layout];

                    if (template.widgets.length === 0) {
                        this.navigateToDashboard(layout.id);
                        this.toast.showSuccess('Dashboard created');
                        return;
                    }

                    // Add each template widget sequentially so ordering/positions
                    // are deterministic, then navigate once all are persisted.
                    const adds = template.widgets.map((w) =>
                        this.dashboardLayoutService.addWidget(layout.id, {
                            widgetType: w.widgetType,
                            title: w.title,
                            gridX: w.gridX ?? 0,
                            gridY: w.gridY ?? 0,
                            gridCols: w.gridCols,
                            gridRows: w.gridRows,
                            config: JSON.stringify(w.config),
                        })
                    );

                    concat(...adds)
                        .pipe(toArray())
                        .subscribe({
                            next: () => {
                                this.navigateToDashboard(layout.id);
                                this.toast.showSuccess('Dashboard created from template');
                            },
                            error: (err) => {
                                console.error('Failed to populate template:', err);
                                // The layout exists; navigate anyway so the user
                                // can finish manually.
                                this.navigateToDashboard(layout.id);
                                this.toast.showError(
                                    'Dashboard created, but some template widgets failed to add'
                                );
                            },
                        });
                },
                error: (err) => {
                    console.error('Failed to create dashboard:', err);
                    this.toast.showError('Failed to create dashboard');
                },
            });
    }

    public renameDashboard(layout: DashboardLayoutInfoFragment, event: Event): void {
        event.stopPropagation();

        const dialogRef = this.dialog.open(PromptDialogComponent, {
            width: '420px',
            data: {
                title: 'Rename dashboard',
                label: 'Dashboard name',
                value: layout.name,
                confirmText: 'Rename',
                maxLength: 256,
            },
        });

        dialogRef.afterClosed().subscribe((name: string | undefined) => {
            if (!name || name === layout.name) {
                return;
            }
            this.dashboardLayoutService.updateLayout(layout.id, { name }).subscribe({
                next: (updated) => {
                    this.dashboardLayouts = this.dashboardLayouts.map((l) =>
                        l.id === layout.id ? { ...l, name: updated.name } : l
                    );
                    this.toast.showSuccess('Dashboard renamed');
                },
                error: (err) => {
                    console.error('Failed to rename dashboard:', err);
                    this.toast.showError('Failed to rename dashboard');
                },
            });
        });
    }

    public setAsDefault(layout: DashboardLayoutInfoFragment, event: Event): void {
        event.stopPropagation();
        this.dashboardLayoutService.updateLayout(layout.id, { isDefault: true }).subscribe({
            next: () => {
                this.dashboardLayouts = this.dashboardLayouts.map((l) => ({
                    ...l,
                    isDefault: l.id === layout.id,
                }));
                this.toast.showSuccess('"{name}" is now the default dashboard', undefined, { name: layout.name });
            },
            error: (err) => {
                console.error('Failed to set default:', err);
                this.toast.showError('Failed to set default dashboard');
            },
        });
    }

    public deleteDashboard(layout: DashboardLayoutInfoFragment, event: Event): void {
        event.stopPropagation();
        if (this.dashboardLayouts.length <= 1) {
            return;
        }

        this.confirm
            .confirmDelete(layout.name, {
                title: 'Delete dashboard?',
                message: 'This permanently deletes "{name}" and its widget layout. This action cannot be undone.',
                messageParams: { name: layout.name },
            })
            .subscribe((confirmed) => {
                if (!confirmed) {
                    return;
                }
                this.dashboardLayoutService.deleteLayout(layout.id).subscribe({
                    next: () => {
                        this.dashboardLayouts = this.dashboardLayouts.filter((l) => l.id !== layout.id);
                        if (this.currentDashboardId === layout.id) {
                            const nextLayout = this.dashboardLayouts[0];
                            if (nextLayout) {
                                this.navigateToDashboard(nextLayout.id);
                            }
                        }
                        this.toast.showSuccess('Dashboard deleted');
                    },
                    error: (err) => {
                        console.error('Failed to delete dashboard:', err);
                        this.toast.showError('Failed to delete dashboard');
                    },
                });
            });
    }

    ngAfterViewInit(): void {
        this.observer
            .observe('(max-width: 1024px)')
            .pipe(
                delay(1),
                map((result) => result.matches),
                untilDestroyed(this)
            )
            .subscribe((isHandset) => {
                this.isHandset = isHandset;
                // On desktop the sidebar is always visible; reset overlay state.
                if (!isHandset) {
                    this.sidebarOpen = false;
                }
            });

        this.router.events
            .pipe(
                untilDestroyed(this),
                filter((e) => e instanceof NavigationEnd)
            )
            .subscribe(() => {
                // Auto-dismiss the overlay sidebar after navigating on mobile.
                this.closeSidebarOnHandset();
                this.updatePageTitle(true);
            });
    }

    public async onLoginClick(): Promise<void> {
        await this.router.navigate(['login']);
    }

    public onLogoutClick(): void {
        this.authService.logout();
        this.workspaceService.clear();
        this.workspaces = [];
        this.eventBusService.emit('onLoginChange', {});
        this.router.navigate(['/login']);
    }
}
