import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { Chart, registerables } from 'chart.js';
import { BaseChartDirective } from 'ng2-charts';
import { EMPTY, Subject } from 'rxjs';

import { AppModule } from './app.module';
import { DashboardModule } from './modules/dashboard/dashboard.module';
import { LineChartWidgetComponent } from './modules/dashboard/widgets/line-chart-widget/line-chart-widget.component';
import { ChartsModule } from './shared/components/charts/charts.module';
import { DeviceMetricsChartComponent } from './shared/components/charts/device-metrics-chart/device-metrics-chart.component';
import { MetricsService } from './shared/services/metrics/metrics.service';

describe('application-wide Chart.js registration', () => {
    let previous: any[];
    let fixtures: ComponentFixture<any>[];
    let response: Subject<any[]>;

    beforeEach(() => {
        // Chart.js has a process-wide registry. A previously visited device
        // chart must not hide missing root providers in the dashboard test.
        previous = [Chart.registry.controllers, Chart.registry.elements, Chart.registry.plugins, Chart.registry.scales]
            .flatMap(registry => Object.values((registry as any).items));
        Chart.unregister(...registerables);
        fixtures = [];
        response = new Subject();
    });

    afterEach(() => {
        response.complete();
        for (const fixture of fixtures) fixture.destroy();
        Chart.unregister(...registerables);
        Chart.register(...previous);
    });

    async function configure(deviceCharts = false): Promise<void> {
        await TestBed.configureTestingModule({
            imports: [AppModule, DashboardModule, ...(deviceCharts ? [ChartsModule] : [])],
            providers: [
                provideHttpClientTesting(),
                { provide: MetricsService, useValue: {
                    getMetricsSeries: () => response,
                    subscribeToMetrics: () => EMPTY,
                } },
            ],
        }).compileComponents();
    }

    function render(kind: 'dashboard' | 'device'): Chart {
        const fixture = TestBed.createComponent<any>(kind === 'dashboard' ? LineChartWidgetComponent : DeviceMetricsChartComponent);
        fixtures.push(fixture);
        fixture.componentRef.setInput('deviceId', 'synthetic-device');
        if (kind === 'dashboard') fixture.componentRef.setInput('refreshInterval', 0);
        const optionsKey = kind === 'dashboard' ? 'chartOptions' : 'lineChartOptions';
        fixture.componentInstance[optionsKey] = { ...fixture.componentInstance[optionsKey], responsive: false, animation: false };
        fixture.detectChanges();
        response.next([{
            metricName: 'temperature', unit: '°C',
            dataPoints: [
                { recordedAt: '2026-11-29T00:00:00Z', metricValue: 20 },
                { recordedAt: '2026-11-29T00:05:00Z', metricValue: 21 },
            ],
        }]);
        fixture.detectChanges();
        const directive = fixture.debugElement.query(By.directive(BaseChartDirective)).injector.get(BaseChartDirective);
        const chart = directive.chart!;
        expect(chart).toBeTruthy();
        expect(chart.scales['x'].type).toBe('category');
        expect(chart.scales['y'].type).toBe('linear');
        expect(chart.data.datasets[0].data).toEqual([20, 21]);
        expect(Chart.registry.getController('line')).toBeTruthy();
        for (const plugin of ['legend', 'tooltip', 'filler']) expect(Chart.registry.getPlugin(plugin)).toBeTruthy();
        return chart;
    }

    it('renders a dashboard chart on a fresh visit without importing the device ChartsModule', async () => {
        await configure();
        render('dashboard');
    });

    for (const order of [['dashboard', 'device'], ['device', 'dashboard']] as const) {
        it(`renders both chart views in ${order.join(' → ')} navigation order`, async () => {
            await configure(true);
            for (const kind of order) {
                const chart = render(kind);
                const canvas = chart.canvas;
                fixtures.at(-1)!.destroy();
                expect(Chart.getChart(canvas)).toBeUndefined();
                fixtures.pop();
            }
        });
    }
});
