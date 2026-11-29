import * as Blockly from 'blockly';
import { javascriptGenerator } from 'blockly/javascript';
import { registerCustomBlocks } from '../blockly/blockly-utils';
import { OperationBlock } from '../blocks/operation';
import { RepeatForBlock } from '../blocks/repeatFor';
import { DynamicDropdownBlock } from '../blocks/dynamic-dropdown';
import { I18nService } from './i18n.service';
import { localizeCustomBlockFields, localizeToolbox } from './blockly-localization';

describe('Blockly presentation localization', () => {
    it('retranslates an option selected in German without changing its value, XML or code', () => {
        const i18n = new I18nService(document); const previous = i18n.locale;
        const workspace = new Blockly.Workspace();
        registerCustomBlocks([new RepeatForBlock('repeatForBlock', { id: 'repeatForBlock' })]);
        try {
            const repeat = workspace.newBlock('repeatForBlock');
            i18n.setLocale('en'); localizeCustomBlockFields(workspace, source => i18n.translate(source));
            i18n.setLocale('de'); repeat.setFieldValue('1', 'intervalType');
            expect(repeat.getField('intervalType')?.getText()).toBe('Minuten');
            const xml = Blockly.Xml.domToText(Blockly.Xml.workspaceToDom(workspace));
            const code = javascriptGenerator.workspaceToCode(workspace);
            i18n.setLocale('en'); localizeCustomBlockFields(workspace, source => i18n.translate(source), true);
            expect(repeat.getField('intervalType')?.getText()).toBe('minutes');
            i18n.setLocale('de');
            expect(repeat.getField('intervalType')?.getText()).toBe('Minuten');
            expect(repeat.getFieldValue('intervalType')).toBe('1');
            expect(Blockly.Xml.domToText(Blockly.Xml.workspaceToDom(workspace))).toBe(xml);
            expect(javascriptGenerator.workspaceToCode(workspace)).toBe(code);
        } finally { workspace.dispose(); i18n.setLocale(previous); }
    });
    it('changes owned labels live without changing XML, code, IDs or user-provided device names', () => {
        const previous = localStorage.getItem('iot.locale');
        const i18n = new I18nService(document);
        i18n.setLocale('en');
        const workspace = new Blockly.Workspace();
        registerCustomBlocks([
            new OperationBlock('operation_9001', { id: 'turnon', name: 'Turn on', hasOutputConnection: true }),
            new RepeatForBlock('repeatForBlock', { id: 'repeatForBlock' }),
            new DynamicDropdownBlock('deviceDropdownOutput', { id: 'selectedDeviceOutput', data: [['Save', 'device-uuid']], isOutput: true }),
        ]);
        try {
            const operation = workspace.newBlock('operation_9001');
            const repeat = workspace.newBlock('repeatForBlock');
            const device = workspace.newBlock('deviceDropdownOutput');
            const originalXml = Blockly.Xml.domToText(Blockly.Xml.workspaceToDom(workspace));
            const originalCode = javascriptGenerator.workspaceToCode(workspace);
            const ids = workspace.getAllBlocks(false).map(block => block.id);
            localizeCustomBlockFields(workspace, source => i18n.translate(source));
            i18n.setLocale('de');
            localizeCustomBlockFields(workspace, source => i18n.translate(source));
            expect(operation.inputList[0].fieldRow[0].getText()).toBe('Einschalten');
            expect(repeat.inputList[0].fieldRow[0].getText()).toBe('wiederhole alle');
            expect(device.getField('selectedDeviceOutput')?.getText()).toBe('Save');
            expect(device.getFieldValue('selectedDeviceOutput')).toBe('device-uuid');
            expect(Blockly.Xml.domToText(Blockly.Xml.workspaceToDom(workspace))).toBe(originalXml);
            expect(javascriptGenerator.workspaceToCode(workspace)).toBe(originalCode);
            expect(workspace.getAllBlocks(false).map(block => block.id)).toEqual(ids);
            i18n.setLocale('en');
            expect(operation.inputList[0].fieldRow[0].getText()).toBe('Turn on');
        } finally {
            workspace.dispose();
            if (previous === null) localStorage.removeItem('iot.locale'); else localStorage.setItem('iot.locale', previous);
            document.documentElement.lang = 'en';
        }
    });
    it('clones only toolbox labels, keeping all identity and callback fields unchanged', () => {
        const original = { kind: 'categoryToolbox', contents: [{ kind: 'category', name: 'Devices', custom: 'DEVICE_ID', contents: [{ kind: 'block', type: 'deviceDropdownOutput' }] }] };
        const translated = localizeToolbox(original, source => source === 'Devices' ? 'Geräte' : source) as typeof original;
        expect(translated.contents[0].name).toBe('Geräte');
        expect(original.contents[0].name).toBe('Devices');
        expect(translated.contents[0].custom).toBe('DEVICE_ID');
        expect(translated.contents[0].contents[0].type).toBe('deviceDropdownOutput');
    });
});
