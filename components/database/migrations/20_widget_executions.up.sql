CREATE TABLE widget_executions (
    id uuid PRIMARY KEY,
    widget_id uuid NOT NULL REFERENCES widgets(id) ON DELETE CASCADE,
    tenant_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status text NOT NULL CHECK (status IN ('QUEUED', 'BUILDING', 'DEPLOYING', 'READY', 'FAILED', 'SUPERSEDED')),
    trigger text NOT NULL CHECK (trigger IN ('MANUAL', 'SCHEDULED', 'UPDATE')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    submitted_at timestamptz,
    message text NOT NULL DEFAULT '',
    output text NOT NULL DEFAULT '' CHECK (octet_length(output) <= 65536),
    source_code text NOT NULL DEFAULT '' CHECK (octet_length(source_code) <= 1048576),
    workspace text NOT NULL DEFAULT '' CHECK (octet_length(workspace) <= 1048576)
);
CREATE INDEX widget_executions_history ON widget_executions(tenant_id, widget_id, created_at DESC, id DESC);
CREATE INDEX widget_executions_pending ON widget_executions(updated_at) WHERE status IN ('QUEUED', 'BUILDING', 'DEPLOYING', 'READY');
