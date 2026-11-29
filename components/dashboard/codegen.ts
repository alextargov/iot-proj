import type { CodegenConfig } from '@graphql-codegen/cli';

const config: CodegenConfig = {
    schema: '../orchestrator/pkg/graphql/*.graphql',
    documents: './src/app/shared/graphql/*.graphql',
    hooks: { afterAllFileWrite: ['prettier --write'] },
    generates: {
        './src/app/shared/graphql/generated.ts': {
            plugins: [
                'typescript',
                'typescript-operations',
                'typescript-apollo-angular',
            ],
        },
    },
};
export default config;
