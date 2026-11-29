import { FormBuilder } from '@angular/forms';
import { of } from 'rxjs';
import { SimulatorDialogComponent } from './simulators.component';

describe('SimulatorDialogComponent', () => {
    function validFixture() {
        const tools = jasmine.createSpyObj('tools', ['saveSimulator']);
        tools.saveSimulator.and.returnValue(of({ id: 'simulator' }));
        const ref = jasmine.createSpyObj('dialog', ['close']);
        const component = new SimulatorDialogComponent(new FormBuilder(), tools, ref, { devices: [] });
        component.form.patchValue({ deviceId: 'device', name: 'Test' });
        return { component, tools, ref };
    }
    it('validates bounds and integer intervals before submitting', () => {
        const tools = jasmine.createSpyObj('tools', ['saveSimulator']);
        tools.saveSimulator.and.returnValue(of({ id: 'simulator' }));
        const ref = jasmine.createSpyObj('dialog', ['close']);
        const component = new SimulatorDialogComponent(new FormBuilder(), tools, ref, { devices: [] });
        component.form.patchValue({ deviceId: 'device', name: 'Test', minValue: 50, maxValue: 20 });
        component.save(); expect(tools.saveSimulator).not.toHaveBeenCalled();
        component.form.patchValue({ minValue: 10, intervalSeconds: 1.5 });
        component.save(); expect(tools.saveSimulator).not.toHaveBeenCalled();
        component.form.patchValue({ intervalSeconds: 5 }); component.save();
        expect(tools.saveSimulator).toHaveBeenCalled(); expect(ref.close).toHaveBeenCalledWith(true);
    });

    it('accepts exact name, metric and unit length limits', () => {
        const { component, tools, ref } = validFixture();
        component.form.patchValue({ name: 'n'.repeat(128), metricName: 'm'.repeat(128), unit: 'u'.repeat(32) });
        expect(component.form.valid).toBeTrue();
        component.save();
        expect(tools.saveSimulator).toHaveBeenCalledTimes(1);
        expect(ref.close).toHaveBeenCalledWith(true);
    });

    for (const [field, maximum] of [['name', 128], ['metricName', 128], ['unit', 32]] as const) {
        it(`rejects ${field} longer than ${maximum} characters`, () => {
            const { component, tools } = validFixture();
            component.form.controls[field].setValue('x'.repeat(maximum + 1));
            expect(component.form.controls[field].hasError('maxlength')).toBeTrue();
            component.save();
            expect(tools.saveSimulator).not.toHaveBeenCalled();
        });
    }

    it('accepts inclusive numeric, interval and period boundaries', () => {
        for (const [intervalSeconds, periodSeconds] of [[1, 2], [3600, 86400]]) {
            const { component, tools } = validFixture();
            component.form.patchValue({ minValue: -1e12, maxValue: 1e12, intervalSeconds, periodSeconds });
            expect(component.form.valid).toBeTrue();
            expect(component.invalidRange).toBeFalse();
            component.save();
            expect(tools.saveSimulator).toHaveBeenCalledTimes(1);
        }
    });

    for (const [field, value] of [
        ['minValue', -1e12 - 1], ['maxValue', 1e12 + 1],
        ['intervalSeconds', 0], ['intervalSeconds', 3601],
        ['periodSeconds', 1], ['periodSeconds', 86401], ['periodSeconds', 2.5],
    ] as const) {
        it(`rejects out-of-contract ${field}=${value}`, () => {
            const { component, tools } = validFixture();
            component.form.controls[field].setValue(value);
            expect(component.form.valid).toBeFalse();
            component.save();
            expect(tools.saveSimulator).not.toHaveBeenCalled();
        });
    }

    it('never submits non-finite metric values', () => {
        for (const value of [NaN, Infinity, -Infinity]) {
            const { component, tools } = validFixture();
            component.form.patchValue({ minValue: value });
            expect(component.invalidRange).toBeTrue();
            component.save();
            expect(tools.saveSimulator).not.toHaveBeenCalled();
        }
    });
});
