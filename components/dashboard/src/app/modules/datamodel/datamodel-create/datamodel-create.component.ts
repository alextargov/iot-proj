import { Component, OnInit, inject } from '@angular/core';
import { I18nService } from '../../../shared/i18n/i18n.service';
import {
    UntypedFormBuilder,
    UntypedFormGroup,
    Validators,
} from '@angular/forms';
import { DataModelInput } from '../../../shared/graphql/generated';
import { Router } from '@angular/router';
import { DatamodelService } from '../../../shared/services/datamodel/datamodel.service';
import { JsonSchemaService } from '../../../shared/services/jsonschema/jsonschema.service';
import { SchemaTemplate } from '../schema-templates';
import { ToastrService } from '../../../shared/services/toastr/toastr.service';
import { HasUnsavedChanges } from '../../../core/guards/unsaved-changes.guard';

export enum SchemaTypeEnum {
    Object = 'object',
    Array = 'array',
    String = 'string',
    Number = 'number',
    Boolean = 'boolean',
}

export enum Mode {
    UI = 'ui',
    CODE = 'code',
}

interface SchemaField {
    key?: string;
    type: SchemaTypeEnum;
    required?: boolean;
    properties?: {
        [key: string]: SchemaField;
    };
    items?: SchemaField; // for array
    // Constraint keywords authored in the visual editor.
    enum?: Array<string | number>;
    format?: string;
    minLength?: number | null;
    maxLength?: number | null;
    minimum?: number | null;
    maximum?: number | null;
    default?: string | number | boolean | null;
    description?: string;
}

@Component({
    standalone: false,
    selector: 'app-datamodel-create',
    templateUrl: './datamodel-create.component.html',
    styleUrls: ['./datamodel-create.component.scss'],
})
export class DatamodelCreateComponent implements OnInit, HasUnsavedChanges {
    private readonly i18n = inject(I18nService);
    private defaultSchema =
        '{\n  "type": "object",\n  "properties": {\n    "temperature": { "type": "number" },\n    "humidity": { "type": "number" },\n    "deviceId": { "type": "string" }\n  },\n  "required": ["temperature", "humidity"]\n}';

    public mode: 'ui' | 'code' = 'code';
    public selectedMode: Mode = Mode.CODE;
    public templateUsed: SchemaTemplate | null = null;
    private submitted = false;

    public datamodelFormGroup: UntypedFormGroup;
    public editorOptions = {
        theme: 'vs-dark',
        language: 'json',
        automaticLayout: true,
        minimap: { enabled: false },
        fontSize: 14,
        wordWrap: 'on',
        formatOnPaste: true,
        formatOnType: true,
        scrollBeyondLastLine: false,
        lineNumbers: 'on',
        folding: true,
        tabSize: 2,
        padding: {
            top: 10,
            bottom: 10,
        },
        scrollbar: {
            vertical: 'auto',
            horizontal: 'auto',
        },
    };

    public editorInstance!: any;

    constructor(
        private fb: UntypedFormBuilder,
        private router: Router,
        private dataModelService: DatamodelService,
        private jsonSchemaService: JsonSchemaService,
        private toast: ToastrService
    ) {}

    public hasUnsavedChanges(): boolean {
        return this.datamodelFormGroup?.dirty && !this.submitted;
    }

    public ngOnInit(): void {
        // Check for template from navigation state
        const template: SchemaTemplate | null = history.state?.template;
        this.templateUsed = template;

        let initialName = '';
        let initialDescription = '';
        let initialSchema = this.defaultSchema;

        if (template) {
            initialName = template.name;
            initialDescription = template.description;
            initialSchema = JSON.stringify(template.schema, null, 2);
        }

        this.datamodelFormGroup = this.fb.group({
            name: [initialName, [Validators.required, Validators.maxLength(128)]],
            description: [initialDescription, [Validators.required, Validators.maxLength(512)]],
            code: [initialSchema, [Validators.required]],
        });

        this.root = JSON.parse(initialSchema);
    }

    public editorInit(editor: any) {
        this.editorInstance = editor;
    }

    public root: SchemaField = { type: SchemaTypeEnum.Object, properties: {} };
    schemaOutput: any = {};

    public generateSchema() {
        this.schemaOutput = this.buildSchema(this.root);
    }

    public saveDatamodel() {
        const dataModelInput: DataModelInput = {
            name: this.datamodelFormGroup.get('name').value,
            description: this.datamodelFormGroup.get('description').value,
            schema: this.buildSchema(this.root),
        };
        this.dataModelService
            .createDataModel(dataModelInput)
            .subscribe({
                next: () => {
                    this.submitted = true;
                    this.toast.showSuccess('Data model created');
                    this.router.navigate(['/datamodel']);
                },
                error: (err) => {
                    console.error('Failed to create data model:', err);
                    this.toast.showError('Failed to create data model');
                },
            });
    }

    public cancel() {
        this.router.navigate(['/datamodel']);
    }

    buildSchema(field: SchemaField): any {
        if (field.type === SchemaTypeEnum.Object) {
            const schema: any = {
                type: SchemaTypeEnum.Object,
                properties: {},
            };

                const required: string[] = [];

            for (const key in field.properties) {
                const prop = field.properties[key];
                schema.properties[key] = this.buildSchema(prop);
                if (prop.required) {
                    required.push(key);
                }
            }

            if (required.length > 0) {
                schema.required = required;
            }

            return schema;
        }

        if (field.type === SchemaTypeEnum.Array) {
            return {
                type: SchemaTypeEnum.Array,
                items: this.buildSchema(field.items!),
            };
        }

        // Primitive: emit type plus any set constraint keywords.
        const schema: any = { type: field.type };
        this.applyConstraints(schema, field);
        return schema;
    }

    /** Copies set (non-empty) constraint keywords onto the output schema,
     *  applying only those relevant to the field's type. */
    private applyConstraints(schema: any, field: SchemaField): void {
        const isString = field.type === SchemaTypeEnum.String;
        const isNumeric =
            (field.type as string) === 'number' ||
            (field.type as string) === 'integer';

        if (field.description) {
            schema.description = field.description;
        }

        if ((isString || isNumeric) && field.enum?.length) {
            schema.enum = [...field.enum];
        }

        if (isString) {
            if (field.format) {
                schema.format = field.format;
            }
            if (this.isSetNumber(field.minLength)) {
                schema.minLength = Number(field.minLength);
            }
            if (this.isSetNumber(field.maxLength)) {
                schema.maxLength = Number(field.maxLength);
            }
        }

        if (isNumeric) {
            if (this.isSetNumber(field.minimum)) {
                schema.minimum = Number(field.minimum);
            }
            if (this.isSetNumber(field.maximum)) {
                schema.maximum = Number(field.maximum);
            }
        }

        if (field.default !== undefined && field.default !== null && field.default !== '') {
            schema.default = this.coerceDefault(field);
        }
    }

    /** True when a numeric constraint input actually holds a value. */
    private isSetNumber(value: number | null | undefined): boolean {
        return value !== null && value !== undefined && !Number.isNaN(Number(value));
    }

    /** Coerces the default value to match the field type. */
    private coerceDefault(field: SchemaField): string | number | boolean {
        const raw = field.default as string | number | boolean;
        if ((field.type as string) === 'number' || (field.type as string) === 'integer') {
            return Number(raw);
        }
        if ((field.type as string) === 'boolean') {
            return raw === true || raw === 'true';
        }
        return String(raw);
    }

    public async onUiToggleClick() {
        const code: string = this.datamodelFormGroup.get('code').value;

        const monacoInstance = (window as any)
            .monaco as typeof import('monaco-editor');
        const model = this.editorInstance?.getModel();
        if (!model) {
            try {
                const isValid = await this.jsonSchemaService.validateSchema(code);
                if (isValid) {
                    this.root = JSON.parse(code);
                    this.mode = Mode.UI;
                }
            } catch {
                this.selectedMode = Mode.CODE;
            }
            return;
        }

        try {
            const isValid = await this.jsonSchemaService.validateSchema(code);
            if (!isValid) {
                throw new Error('Invalid JSON schema');
            }
            monacoInstance.editor.setModelMarkers(model, 'owner', []);
        } catch (error) {
            this.selectedMode = Mode.CODE;
            const markers = [];

            if (!code.trim()) {
                markers.push({
                    severity: monacoInstance.MarkerSeverity.Error,
                    message: this.i18n.message('Code cannot be empty.'),
                    startLineNumber: 1,
                    startColumn: 1,
                    endLineNumber: 1,
                    endColumn: 2,
                });
            }

            monacoInstance.editor.setModelMarkers(model, 'owner', markers);
            this.toast.showError(
                'Fix the JSON schema errors before switching to the visual editor.'
            );
            return;
        }
        this.root = this.buildSchema(JSON.parse(code));
        this.mode = Mode.UI;
    }

    public onCodeToggleClick() {
        const a = JSON.stringify(this.buildSchema(this.root), null, 2); // 2 spaces indentation and newlines
        this.datamodelFormGroup.get('code').setValue(a);
        this.mode = Mode.CODE;

        setTimeout(() => {
            if (this.editorInstance) {
                this.editorInstance.getAction('editor.action.formatDocument').run();
            }
        })


    }
}
