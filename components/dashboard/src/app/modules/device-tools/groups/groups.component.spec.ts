import { CommonModule } from '@angular/common';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { FormsModule } from '@angular/forms';
import { By } from '@angular/platform-browser';
import { NoopAnimationsModule } from '@angular/platform-browser/animations';
import { Router, RouterLink } from '@angular/router';
import { RouterTestingModule } from '@angular/router/testing';
import { of } from 'rxjs';

import { descendantIds, groupHierarchy, GroupsComponent } from './groups.component';
import { DeviceGroupInfoFragment } from '../../../shared/graphql/generated';
import { MaterialModule } from '../../../shared/material.module';
import { I18nModule } from '../../../shared/i18n/i18n.module';
import { DeviceGroupService } from '../../../shared/services/device-group/device-group.service';
import { DeviceService } from '../../../shared/services/device/device.service';
import { AuthService } from '../../../shared/services/auth/auth.service';
import { ConfirmDialogService } from '../../../shared/components/confirm-dialog/confirm-dialog.service';

const group = (id: string, parentId: string | null = null): DeviceGroupInfoFragment => ({ id, name: id, parentId, deviceIds: [], description: null });
describe('device group hierarchy', () => {
    it('orders roots before descendants and excludes descendants from valid parents', () => {
        const groups = [group('child', 'root'), group('root'), group('grandchild', 'child'), group('other')];
        expect(groupHierarchy(groups).map(r => [r.group.id, r.depth])).toEqual([['root', 0], ['child', 1], ['grandchild', 2], ['other', 0]]);
        expect([...descendantIds(groups, 'root')]).toEqual(['root', 'child', 'grandchild']);
    });
    it('handles orphaned or cyclic legacy groups without hanging', () => {
        const groups = [group('a', 'b'), group('b', 'a'), group('orphan', 'deleted')];
        expect(groupHierarchy(groups).length).toBe(3);
        expect(descendantIds(groups, 'a').size).toBe(2);
    });
});

describe('GroupsComponent navigation', () => {
    let fixture: ComponentFixture<GroupsComponent>;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            declarations: [GroupsComponent],
            imports: [CommonModule, FormsModule, MaterialModule, I18nModule, NoopAnimationsModule, RouterTestingModule],
            providers: [
                { provide: DeviceGroupService, useValue: { list: () => of([{ ...group('group-1'), deviceIds: ['device-1'] }]) } },
                { provide: DeviceService, useValue: { getAllDevices: () => of([{ id: 'device-1', name: 'Kitchen sensor' }]) } },
                { provide: AuthService, useValue: { hasRole: () => false } },
                { provide: ConfirmDialogService, useValue: jasmine.createSpyObj('ConfirmDialogService', ['confirmDelete']) },
            ],
        }).compileComponents();
        fixture = TestBed.createComponent(GroupsComponent);
        fixture.detectChanges();
        fixture.componentInstance.select('group-1');
        fixture.detectChanges();
    });

    it('uses Angular routing for the filtered device list and member detail buttons', () => {
        const router = TestBed.inject(Router);
        const navigate = spyOn(router, 'navigateByUrl').and.resolveTo(true);
        const buttons = fixture.debugElement.queryAll(By.directive(RouterLink));

        expect(fixture.nativeElement.querySelector('a')).toBeNull();
        expect(buttons.length).toBe(2);
        for (const [index, path] of ['/devices?group=group-1', '/devices/device-1'].entries()) {
            const button: HTMLButtonElement = buttons[index].nativeElement;
            expect(button.tagName).toBe('BUTTON');
            expect(button.type).toBe('button');
            button.click();
            expect(router.serializeUrl(navigate.calls.mostRecent().args[0] as any)).toBe(path);
        }
        expect(navigate).toHaveBeenCalledTimes(2);
    });
});
