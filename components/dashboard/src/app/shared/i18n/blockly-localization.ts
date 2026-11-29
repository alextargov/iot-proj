import * as Blockly from 'blockly';

type Translate = (source: string) => string;
const localizedFields = new WeakSet<Blockly.Field>();

/** Translate presentation only: field values, device options, block IDs and XML remain intact. */
export function localizeCustomBlockFields(workspace: Blockly.Workspace, translate: Translate, refresh = false): void {
    for (const block of workspace.getAllBlocks(false)) {
        if (!/^(operation_\d+|aggregation_\d+|repeatForBlock|deviceDropdownInput|deviceDropdownOutput)$/.test(block.type)) continue;
        for (const input of block.inputList) for (const field of input.fieldRow) {
            const label = field instanceof Blockly.FieldLabel;
            const dropdown = field instanceof Blockly.FieldDropdown && (
                field.name === 'MODE' || field.name === 'intervalType' ||
                field.getOptions(false).every(option => option[1] === 'none')
            );
            // Never translate FieldTextInput or device names in real device options.
            if (!label && !dropdown) continue;
            const fresh = !localizedFields.has(field);
            if (fresh) {
                if (dropdown && field instanceof Blockly.FieldDropdown) {
                    const getOptions = field.getOptions.bind(field);
                    // Blockly caches the selected option's display text when the
                    // value changes. Always resolve from the original options,
                    // not that potentially already-translated selected label.
                    field.getText = () => {
                        const option = getOptions(false).find(([, value]) => value === field.getValue());
                        return typeof option?.[0] === 'string' ? translate(option[0]) : '';
                    };
                    field.getOptions = (useCache?: boolean) => getOptions(useCache).map(([text, value]) =>
                        [typeof text === 'string' ? translate(text) : text, value]);
                } else {
                    const getText = field.getText.bind(field);
                    field.getText = () => translate(getText());
                }
                localizedFields.add(field);
            }
            const sourceBlock = field.getSourceBlock();
            if ((fresh || refresh) && sourceBlock instanceof Blockly.BlockSvg && sourceBlock.rendered) field.forceRerender();
        }
    }
}

/** Clone toolbox display labels only, leaving type/custom/button callback IDs untouched. */
export function localizeToolbox(toolbox: string | object | undefined, translate: Translate): string | object | undefined {
    if (!toolbox || typeof toolbox === 'string') return toolbox;
    const clone = JSON.parse(JSON.stringify(toolbox));
    function visit(node: { kind?: string; name?: string; text?: string; contents?: unknown[] }): void {
        if (node.kind === 'category' && node.name) node.name = translate(node.name);
        if (['label', 'button'].includes(node.kind ?? '') && node.text) node.text = translate(node.text);
        node.contents?.forEach(child => visit(child as typeof node));
    }
    visit(clone);
    return clone;
}
