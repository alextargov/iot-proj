// Run from components/dashboard: node src/app/shared/i18n/check-catalog.mjs
// Uses the project's existing compilers; no runtime dependencies or generated files.
import fs from 'node:fs';
import path from 'node:path';
import ts from 'typescript';
import { parseTemplate } from '@angular/compiler';

const root = path.resolve('src/app');
const keys = new Set();
const missing = new Map();
const raw = new Map();
const duplicates = [];
function source(file) { return ts.createSourceFile(file, fs.readFileSync(file, 'utf8'), ts.ScriptTarget.Latest, true); }
for (const file of ['legacy-translations.ts', 'i18n.service.ts']) {
    const ast = source(path.join(root, 'shared/i18n', file));
    function visit(node) {
        if (ts.isVariableDeclaration(node) && ['GERMAN', 'LEGACY_GERMAN'].includes(node.name.getText(ast))) {
            let value = node.initializer;
            if (ts.isSatisfiesExpression(value)) value = value.expression;
            for (const p of value.properties) {
                if (!ts.isPropertyAssignment(p)) continue;
                const key = p.name.text;
                if (keys.has(key)) duplicates.push(key);
                keys.add(key);
                if (!ts.isStringLiteral(p.initializer) || !p.initializer.text.trim()) throw new Error(`Empty translation: ${key}`);
                const placeholders = s => [...s.matchAll(/\{(\w+)\}/g)].map(m => m[1]).sort().join(',');
                if (placeholders(key) !== placeholders(p.initializer.text)) throw new Error(`Placeholder mismatch: ${key}`);
            }
        }
        ts.forEachChild(node, visit);
    }
    visit(ast);
}
function requireKey(key, file) { if (key && !keys.has(key)) missing.set(key, path.relative(root, file)); }
function files(dir) { return fs.readdirSync(dir, { withFileTypes: true }).flatMap(e => e.isDirectory() ? files(path.join(dir, e.name)) : [path.join(dir, e.name)]); }
let templates = 0;
for (const file of files(root)) {
    if (file.endsWith('.html')) {
        templates++;
        const content = fs.readFileSync(file, 'utf8');
        const parsed = parseTemplate(content, file, { preserveWhitespaces: true });
        if (parsed.errors?.length) throw new Error(`${file}: ${parsed.errors}`);
        function expression(ast) {
            if (!ast || typeof ast !== 'object') return;
            if (ast.constructor.name === 'BindingPipe' && ast.name === 't') display(ast.exp);
            for (const [name, value] of Object.entries(ast)) {
                if (['sourceSpan', 'span', 'nameSpan'].includes(name)) continue;
                if (Array.isArray(value)) value.forEach(expression);
                else if (value && typeof value === 'object') expression(value);
            }
        }
        function display(ast) {
            if (!ast) return;
            if (ast.constructor.name === 'LiteralPrimitive' && typeof ast.value === 'string') requireKey(ast.value, file);
            if (ast.constructor.name === 'Conditional') { display(ast.trueExp); display(ast.falseExp); }
        }
        function visit(node, excluded = false) {
            excluded ||= ['mat-icon', 'code', 'pre', 'script', 'style'].includes(node.name);
            if (!excluded && node.constructor.name === 'Text') {
                const value = node.value.trim().replace(/\s+/g, ' ');
                if (/[A-Za-z]/.test(value) && !['v', 'ID', 'URL', 'UI', 'Client ID', 'OAuth URL', 'Bearer Token', '− v', 'English', 'Deutsch'].includes(value)) raw.set(value, path.relative(root, file));
            }
            if (!excluded && node.constructor.name === 'BoundText') {
                for (const text of node.value.ast.strings ?? []) {
                    const value = text.trim().replace(/\s+/g, ' ');
                    // Revision markers and protocol identifiers are not prose.
                    if (/[A-Za-z]/.test(value) && !['v', '− v', '(v', '· SSDP'].includes(value)) raw.set(value, path.relative(root, file));
                }
            }
            for (const a of node.attributes ?? []) {
                if (['title', 'message', 'label', 'actionText', 'retryText'].includes(a.name) && a.value) requireKey(a.value, file);
            }
            if (!excluded) expression(node.value?.ast);
            for (const input of node.inputs ?? []) expression(input.value?.ast);
            for (const name of ['children', 'branches', 'groups', 'cases']) for (const child of node[name] ?? []) visit(child, excluded);
        }
        parsed.nodes.forEach(n => visit(n));
    } else if (file.endsWith('.ts') && !file.endsWith('.spec.ts') && !file.includes('/i18n/') && !file.endsWith('generated.ts')) {
        const ast = source(file);
        const component = file.endsWith('.component.ts') || /status-config.utils|schedule-presets/.test(file);
        const templatesFile = /(?:widget-templates|dashboard-templates|schema-templates)\.ts$/.test(file);
        function visit(node) {
            if (ts.isCallExpression(node) && /(?:showSuccess|showError|showWarning|showInfo|\.message|\.translate)$/.test(node.expression.getText(ast))) {
                if (ts.isStringLiteral(node.arguments[0])) requireKey(node.arguments[0].text, file);
            }
            if (component && ts.isPropertyAssignment(node) && ['label', 'tooltip', 'displayName', 'confirmText', 'cancelText', 'message', 'text'].includes(node.name.text) && ts.isStringLiteral(node.initializer)) requireKey(node.initializer.text, file);
            // Only catalog-level template copy, never JSON-schema property descriptions or embedded code.
            if (ts.isPropertyAssignment(node) && ts.isStringLiteral(node.initializer)) {
                const line = ast.getLineAndCharacterOfPosition(node.getStart(ast)).line;
                const indentation = ast.text.split('\n')[line].match(/^\s*/)[0].length;
                if (templatesFile && indentation === 8 && ['name', 'description'].includes(node.name.text)) requireKey(node.initializer.text, file);
                if (/schedule-presets\.ts$/.test(file) && node.name.text === 'description') requireKey(node.initializer.text, file);
                if (component && node.name.text === 'title') requireKey(node.initializer.text, file);
            }
            ts.forEachChild(node, visit);
        }
        visit(ast);
    }
}
console.log(JSON.stringify({ catalogKeys: keys.size, templates, duplicates, missing: Object.fromEntries(missing), rawText: Object.fromEntries(raw) }, null, 2));
if (duplicates.length || missing.size || raw.size) process.exitCode = 1;
