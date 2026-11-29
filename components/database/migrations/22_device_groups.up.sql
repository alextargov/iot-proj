BEGIN;
SET LOCAL lock_timeout = '5s';

-- Composite FKs make cross-workspace parents and device assignments impossible.
ALTER TABLE devices ADD CONSTRAINT devices_tenant_id_id_unique UNIQUE (tenant_id, id);
CREATE TABLE device_groups (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name varchar(256) NOT NULL CHECK (length(btrim(name)) > 0),
    description text CHECK (length(description) <= 4096),
    parent_id uuid,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT device_groups_tenant_id_id_unique UNIQUE (tenant_id, id),
    CONSTRAINT device_groups_not_self_parent CHECK (parent_id IS DISTINCT FROM id),
    CONSTRAINT device_groups_parent_fkey FOREIGN KEY (tenant_id, parent_id)
        REFERENCES device_groups(tenant_id, id) ON DELETE NO ACTION
);
CREATE INDEX idx_device_groups_parent ON device_groups(tenant_id, parent_id);
CREATE TABLE device_group_devices (
    tenant_id uuid NOT NULL,
    group_id uuid NOT NULL,
    device_id uuid NOT NULL,
    PRIMARY KEY (tenant_id, group_id, device_id),
    CONSTRAINT device_group_devices_group_fkey FOREIGN KEY (tenant_id, group_id)
        REFERENCES device_groups(tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT device_group_devices_device_fkey FOREIGN KEY (tenant_id, device_id)
        REFERENCES devices(tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_device_group_devices_device ON device_group_devices(tenant_id, device_id);

COMMIT;
