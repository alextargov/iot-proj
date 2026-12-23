import { firstValueFrom, of, throwError } from 'rxjs';
import {
    AlertEventStatus,
    GetAlertEventsGQL,
    GetAlertEventsQuery,
    GetAllDevicesGQL,
    GetAllWidgetsGQL,
} from '../../graphql/generated';
import { DashboardService } from './dashboard.service';

describe('DashboardService overview availability', () => {
    let service: DashboardService;
    let alerts: jasmine.SpyObj<GetAlertEventsGQL>;

    beforeEach(() => {
        const devices = jasmine.createSpyObj<GetAllDevicesGQL>('devices', [
            'fetch',
        ]);
        const widgets = jasmine.createSpyObj<GetAllWidgetsGQL>('widgets', [
            'fetch',
        ]);
        alerts = jasmine.createSpyObj<GetAlertEventsGQL>('alerts', ['fetch']);
        devices.fetch.and.returnValue(of({ data: { devices: [] } }));
        widgets.fetch.and.returnValue(of({ data: { widgets: [] } }));
        service = new DashboardService(devices, widgets, alerts);
    });

    it('keeps the fleet overview available without reporting zero alerts on failure', async () => {
        alerts.fetch.and.returnValue(
            throwError(() => new Error('Unavailable'))
        );

        const overview = await firstValueFrom(service.getOverview());

        expect(overview.openAlerts).toBeNull();
        expect(overview.stats.devices.total).toBe(0);
        expect(overview.hasMoreAlertEvents).toBeFalse();
    });

    it('distinguishes a successfully loaded empty page from unavailable data', async () => {
        alerts.fetch.and.returnValue(
            of({
                data: {
                    alertEvents: {
                        data: [],
                        totalCount: 0,
                        pageInfo: {
                            startCursor: null,
                            endCursor: null,
                            hasNextPage: false,
                        },
                    },
                },
            })
        );

        const overview = await firstValueFrom(service.getOverview());

        expect(overview.openAlerts).toBe(0);
        expect(overview.hasMoreAlertEvents).toBeFalse();
    });

    it('marks the unacknowledged count as partial when more events exist', async () => {
        const event = (
            status: AlertEventStatus,
            id: string
        ): GetAlertEventsQuery['alertEvents']['data'][number] => ({
            id,
            status,
            triggeredValues: '{}',
            triggeredAt: '2026-11-30T00:00:00Z',
        });
        alerts.fetch.and.returnValue(
            of({
                data: {
                    alertEvents: {
                        data: [
                            event(AlertEventStatus.Triggered, 'open'),
                            event(
                                AlertEventStatus.Acknowledged,
                                'acknowledged'
                            ),
                            event(AlertEventStatus.Resolved, 'resolved'),
                        ],
                        totalCount: 101,
                        pageInfo: {
                            startCursor: null,
                            endCursor: 'cursor',
                            hasNextPage: true,
                        },
                    },
                },
            })
        );

        const overview = await firstValueFrom(service.getOverview());

        expect(overview.openAlerts).toBe(1);
        expect(overview.hasMoreAlertEvents).toBeTrue();
    });

    it('uses totalCount when the alert API returns its non-paginating pageInfo', async () => {
        const data: GetAlertEventsQuery['alertEvents']['data'] = Array.from(
            { length: 100 },
            (_, index) => ({
                id: `event-${index}`,
                status: AlertEventStatus.Resolved,
                triggeredValues: '{}',
                triggeredAt: '2026-11-30T00:00:00Z',
            })
        );
        alerts.fetch.and.returnValue(
            of({
                data: {
                    alertEvents: {
                        data,
                        totalCount: 101,
                        pageInfo: {
                            startCursor: null,
                            endCursor: null,
                            hasNextPage: false,
                        },
                    },
                },
            })
        );

        const overview = await firstValueFrom(service.getOverview());

        expect(overview.openAlerts).toBe(0);
        expect(overview.hasMoreAlertEvents).toBeTrue();
    });
});
