// connect device with the app - like CMP

import { AfterViewInit, Component, ElementRef, OnDestroy, OnInit, ViewChild } from '@angular/core';
import { MatPaginator } from '@angular/material/paginator';
import { MatSort } from '@angular/material/sort';
import { MatTableDataSource } from '@angular/material/table';
import { Subject } from 'rxjs';
import { finalize, takeUntil } from 'rxjs/operators';
import { DeviceService } from 'src/app/shared/services/device/device.service';
import { ContentHeaderButton } from '../../../shared/components/content-header/content-header.component';
import { Router, ActivatedRoute } from '@angular/router';
import { DeviceInfoFragment } from 'src/app/shared/graphql/generated';
import { MatDialog } from '@angular/material/dialog';
import { DeviceDeleteComponent } from '../device-delete/device-delete.component';
import { DeviceEditDialogComponent } from '../device-edit-dialog/device-edit-dialog.component';
import { getDeviceStatusConfig, StatusConfig } from 'src/app/shared/utils/status-config.utils';
import { AuthService } from 'src/app/shared/services/auth/auth.service';
import { ToastrService } from 'src/app/shared/services/toastr/toastr.service';
import { DeviceStatus } from 'src/app/shared/graphql/generated';
import { DeviceGroupInfoFragment } from 'src/app/shared/graphql/generated';
import { DeviceGroupService } from 'src/app/shared/services/device-group/device-group.service';

@Component({
    standalone: false,
    selector: 'app-devices-list',
    templateUrl: './devices-list.component.html',
    styleUrls: ['./devices-list.component.scss'],
})
export class DevicesListComponent implements OnInit, AfterViewInit, OnDestroy {
    displayedColumns: string[] = [
        'name',
        'description',
        'tags',
        'status',
        'actions',
    ];
    dataSource = new MatTableDataSource<DeviceInfoFragment>();
    activeTagFilter: string | null = null;
    /** Status deep-link filter: 'active' | 'initial' | 'issues' | null. */
    public activeStatusFilter: string | null = null;
    /** All distinct tags in use across the tenant's devices (server-sourced). */
    public availableTags: string[] = [];
    public deviceGroups: DeviceGroupInfoFragment[] = [];
    public activeGroupFilter: string | null = null;
    public groupLoadError = false;
    /** Human-readable search term for the empty-results message. */
    public searchTerm = '';
    public loading = true;
    public loadError = false;
    private searchFilter: string = '';
    private destroy$ = new Subject<void>();

    public buttons: ContentHeaderButton[] = [];

    @ViewChild(MatPaginator) public paginator: MatPaginator;
    @ViewChild(MatSort) public sort: MatSort;
    @ViewChild('fileInput') public fileInput!: ElementRef<HTMLInputElement>;

    public ngAfterViewInit() {
        this.dataSource.paginator = this.paginator;
        this.dataSource.sort = this.sort;
    }

    constructor(
        private deviceService: DeviceService,
        private router: Router,
        private route: ActivatedRoute,
        private dialog: MatDialog,
        private authService: AuthService,
        private toast: ToastrService,
        private groups: DeviceGroupService
    ) {}

    /** Whether the current user may perform write operations (OPERATOR+). */
    public get canWrite(): boolean {
        return this.authService.hasRole('OPERATOR');
    }

    public ngOnInit(): void {
        if (this.canWrite) {
            this.buttons = [
                {
                    text: 'Import',
                    icon: 'upload',
                    action: this.onImportClick.bind(this),
                    color: '',
                },
                {
                    text: 'Create device',
                    icon: 'add',
                    action: this.onAddClick.bind(this),
                    color: 'primary',
                },
            ];
        }

        this.dataSource.filterPredicate = (data: DeviceInfoFragment, filter: string) => {
            // Parse the combined filter
            const { search, tag, status, group } = JSON.parse(filter || '{}');

            if (group && !this.deviceGroups.find(g => g.id === group)?.deviceIds.includes(data.id)) return false;

            // Status deep-link filter (from the Home overview cards).
            if (status && !this.matchesStatus(data, status)) {
                return false;
            }

            // Check tag filter first
            if (tag && !data.tags?.includes(tag)) {
                return false;
            }

            // Then check search filter
            if (search) {
                const searchStr = search.toLowerCase();
                return (
                    data.name.toLowerCase().includes(searchStr) ||
                    (data.description?.toLowerCase().includes(searchStr) ?? false) ||
                    (data.tags?.some(t => t.toLowerCase().includes(searchStr)) ?? false)
                );
            }

            return true;
        };

        // Deep-link: Home stat segments navigate with ?status=active|initial|issues.
        this.activeStatusFilter = this.route.snapshot.queryParamMap.get('status');
        this.activeGroupFilter = this.route.snapshot.queryParamMap.get('group');
        this.loadGroups();

        this.loadDevices();

        this.deviceService.getDeviceTags().subscribe((tags) => {
            this.availableTags = tags;
        });

        // Live status: update the matching device's badge as status changes
        // arrive (wildcard subscription covers all devices in the list).
        this.deviceService
            .subscribeToDeviceStatus()
            .pipe(takeUntil(this.destroy$))
            .subscribe({
                next: (event) => {
                    const rows = this.dataSource.data;
                    const idx = rows.findIndex((d) => d.id === event.deviceId);
                    if (idx !== -1) {
                        rows[idx] = { ...rows[idx], status: event.status };
                        this.dataSource.data = [...rows];
                    }
                },
                error: () => {
                    /* non-fatal; list still loads via query */
                },
            });
    }

    public ngOnDestroy(): void {
        this.destroy$.next();
        this.destroy$.complete();
    }

    private loadDevices(): void {
        this.loading = true;
        this.loadError = false;
        this.deviceService
            .getAllDevices()
            .pipe(
                takeUntil(this.destroy$),
                finalize(() => {
                    // Guarantee the spinner is dismissed once the request
                    // settles (next, error, or completion) so the list can
                    // never hang on the loading state.
                    this.loading = false;
                })
            )
            .subscribe({
                next: (deviceList) => {
                    this.dataSource.data = deviceList;
                    // Re-apply any active filters (e.g. a status deep-link)
                    // now that rows exist.
                    this.applyFilters();
                },
                error: () => {
                    this.loadError = true;
                    this.toast.showError('Failed to load devices');
                },
            });
    }

    /** Retry entry point for the error state. */
    public reload(): void {
        this.loadDevices();
        this.loadGroups();
    }

    private loadGroups(): void {
        this.groupLoadError = false;
        this.groups.list().pipe(takeUntil(this.destroy$)).subscribe({
            next: groups => { this.deviceGroups = groups; this.applyFilters(); },
            error: () => { this.groupLoadError = true; this.deviceGroups = []; this.applyFilters(); },
        });
    }

    public selectGroupFilter(group: string | null): void {
        this.activeGroupFilter = group;
        this.applyFilters();
        this.router.navigate([], { relativeTo: this.route, queryParams: { group }, queryParamsHandling: 'merge', replaceUrl: true });
    }

    private applyFilters(): void {
        this.dataSource.filter = JSON.stringify({
            search: this.searchFilter,
            tag: this.activeTagFilter,
            status: this.activeStatusFilter,
            group: this.activeGroupFilter,
        });

        if (this.dataSource.paginator) {
            this.dataSource.paginator.firstPage();
        }
    }

    /** Whether a device matches a Home deep-link status token. "issues"
     *  groups ERROR and UNREACHABLE together (matching the overview card). */
    private matchesStatus(device: DeviceInfoFragment, status: string): boolean {
        switch (status) {
            case 'active':
                return device.status === DeviceStatus.Active;
            case 'initial':
                return device.status === DeviceStatus.Initial;
            case 'issues':
                return (
                    device.status === DeviceStatus.Error ||
                    device.status === DeviceStatus.Unreachable
                );
            default:
                return true;
        }
    }

    public clearStatusFilter(): void {
        this.activeStatusFilter = null;
        this.applyFilters();
    }

    /** Human-readable label for the active status filter chip. */
    public get statusFilterLabel(): string {
        switch (this.activeStatusFilter) {
            case 'active':
                return 'Active';
            case 'initial':
                return 'Initial';
            case 'issues':
                return 'Issues';
            default:
                return '';
        }
    }

    public applyFilter(event: Event): void {
        const raw = (event.target as HTMLInputElement).value.trim();
        this.searchTerm = raw;
        this.searchFilter = raw.toLowerCase();
        this.applyFilters();
    }

    public filterByTag(tag: string, event: Event): void {
        event.stopPropagation();
        this.activeTagFilter = tag;
        this.applyFilters();
    }

    /**
     * Selects a tag from the dropdown. Uses the same client-side combined
     * predicate as the text search so the two filters compose instead of one
     * clobbering the other.
     */
    public selectTagFilter(tag: string | null): void {
        this.activeTagFilter = tag;
        this.applyFilters();
    }

    public clearTagFilter(): void {
        this.activeTagFilter = null;
        this.applyFilters();
    }

    public getStatusConfig(status: string): StatusConfig {
        return getDeviceStatusConfig(status);
    }

    public async onAddClick(): Promise<void> {
        await this.router.navigate(['devices/create']);
    }

    public onDelete(device: DeviceInfoFragment): void {
        const dialogRef = this.dialog.open(DeviceDeleteComponent, {
            data: {
                device,
            },
        });

        dialogRef.afterClosed().subscribe((deviceToDelete) => {
            if (deviceToDelete) {
                this.deviceService.deleteDevice(deviceToDelete).subscribe({
                    next: () => {
                        this.dataSource.data = this.dataSource.data.filter(
                            (device) => device.id !== deviceToDelete
                        );
                        this.toast.showSuccess('Device deleted');
                    },
                    error: () => this.toast.showError('Failed to delete device'),
                });
            }
        });
    }

    public onDuplicate(device: DeviceInfoFragment): void {
        this.deviceService.cloneDevice(device.id).subscribe({
            next: (cloned) => {
                if (cloned) {
                    this.deviceService.getAllDevices().subscribe((deviceList) => {
                        this.dataSource.data = deviceList;
                    });
                    this.toast.showSuccess('Device "{name}" duplicated', undefined, { name: device.name });
                }
            },
            error: () => this.toast.showError('Failed to duplicate device'),
        });
    }

    public onExport(device: DeviceInfoFragment): void {
        // Auth credentials are intentionally omitted from the export to avoid
        // leaking secrets in plaintext JSON. Import re-creates the device
        // without credentials, which can be re-added afterwards.
        const exportData = {
            name: device.name,
            description: device.description,
            status: device.status,
            tags: device.tags,
            host: device.host
                ? {
                      url: device.host.url,
                      turnOnEndpoint: device.host.turnOnEndpoint,
                      turnOffEndpoint: device.host.turnOffEndpoint,
                  }
                : null,
            exportedAt: new Date().toISOString(),
        };

        const blob = new Blob([JSON.stringify(exportData, null, 2)], {
            type: 'application/json',
        });
        const url = URL.createObjectURL(blob);
        const link = document.createElement('a');
        link.href = url;
        link.download = `${device.name.toLowerCase().replace(/\s+/g, '-')}-device.json`;
        link.click();
        URL.revokeObjectURL(url);

        this.toast.showSuccess('Device exported successfully');
    }

    public onImportClick(): void {
        this.fileInput.nativeElement.click();
    }

    public onFileSelected(event: Event): void {
        const input = event.target as HTMLInputElement;
        if (!input.files?.length) return;

        const file = input.files[0];
        const reader = new FileReader();

        reader.onload = () => {
            try {
                const content = JSON.parse(reader.result as string);

                if (!content.name) {
                    this.toast.showError('Invalid device file: missing name');
                    input.value = '';
                    return;
                }

                const existingNames = this.dataSource.data.map((d) =>
                    d.name.toLowerCase()
                );
                let importName = content.name;
                if (existingNames.includes(importName.toLowerCase())) {
                    importName = `${content.name} (Imported)`;
                }

                const createInput: any = {
                    name: importName,
                    description: content.description || undefined,
                    status: content.status || 'INITIAL',
                    tags: content.tags || [],
                    dataModel: '',
                };
                if (content.host?.url) {
                    createInput.host = {
                        url: content.host.url,
                        turnOnEndpoint: content.host.turnOnEndpoint,
                        turnOffEndpoint: content.host.turnOffEndpoint,
                    };
                }

                this.deviceService.createDevice(createInput).subscribe({
                    next: (result) => {
                        if (result.data?.createDevice) {
                            this.dataSource.data = [
                                ...this.dataSource.data,
                                result.data.createDevice as DeviceInfoFragment,
                            ];
                        }
                        this.toast.showSuccess('Device imported successfully');
                    },
                    error: (err) => {
                        console.error('Error importing device:', err);
                        this.toast.showError('Failed to import device');
                    },
                });
            } catch (err) {
                console.error('Error parsing file:', err);
                this.toast.showError('Invalid JSON file');
            }

            input.value = '';
        };

        reader.readAsText(file);
    }

    public onRowKeydown(device: DeviceInfoFragment, event: Event): void {
        // Nested buttons keep their own native keyboard activation; only a
        // focused row may invoke the row's Enter/Space shortcut.
        if (event.target !== event.currentTarget) return;
        event.preventDefault();
        this.onRowClick(device);
    }

    public onRowClick(device: DeviceInfoFragment): void {
        this.router.navigate(['devices', device.id]);
    }

    public onEdit(device: DeviceInfoFragment): void {
        const dialogRef = this.dialog.open(DeviceEditDialogComponent, {
            data: { device },
            autoFocus: 'dialog',
        });

        dialogRef.afterClosed().subscribe((input) => {
            if (!input) {
                return;
            }
            this.deviceService.updateDevice(device.id, input).subscribe({
                next: (result) => {
                    const updated = result.data?.updateDevice;
                    if (updated) {
                        this.dataSource.data = this.dataSource.data.map((d) =>
                            d.id === updated.id ? updated : d
                        );
                    }
                    this.toast.showSuccess('Device "{name}" updated', undefined, { name: device.name });
                },
                error: () => this.toast.showError('Failed to update device'),
            });
        });
    }
}
