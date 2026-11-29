BEGIN;
SET LOCAL lock_timeout = '5s';

-- Never silently delete team data or assign it to the organization owner.
-- Roll back migration 22 first, then explicitly export/remove team resources
-- before attempting this downgrade. Personal resources are left untouched.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM tenants t WHERE t.organization_id IS NOT NULL AND (
            EXISTS (SELECT 1 FROM devices x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM widgets x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM widget_executions x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM data_models x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM alert_rules x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM alert_events x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM dashboard_layouts x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM dashboard_widgets x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM automation_rules x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM integrations x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM audit_logs x WHERE x.tenant_id = t.id) OR
            EXISTS (SELECT 1 FROM device_metrics x WHERE x.tenant_id = t.id::text) OR
            EXISTS (SELECT 1 FROM device_metrics_hourly x WHERE x.tenant_id = t.id::text)
        )
    ) THEN
        RAISE EXCEPTION 'cannot downgrade shared workspaces while organization resource data exists';
    END IF;
END;
$$;

ALTER TABLE devices DROP CONSTRAINT tenant_id_fkey;
ALTER TABLE devices ADD CONSTRAINT tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE widgets DROP CONSTRAINT tenant_id_fkey;
ALTER TABLE widgets ADD CONSTRAINT tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE data_models DROP CONSTRAINT tenant_id_fkey;
ALTER TABLE data_models ADD CONSTRAINT tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE alert_rules DROP CONSTRAINT alert_rules_tenant_id_fkey;
ALTER TABLE alert_rules ADD CONSTRAINT alert_rules_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE dashboard_layouts DROP CONSTRAINT dashboard_layouts_tenant_id_fkey;
ALTER TABLE dashboard_layouts ADD CONSTRAINT dashboard_layouts_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE dashboard_widgets DROP CONSTRAINT dashboard_widgets_tenant_fkey;
ALTER TABLE dashboard_widgets ADD CONSTRAINT dashboard_widgets_tenant_fkey FOREIGN KEY (tenant_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_tenant_id_fkey;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE integrations DROP CONSTRAINT integrations_tenant_id_fkey;
ALTER TABLE integrations ADD CONSTRAINT integrations_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE widget_executions DROP CONSTRAINT widget_executions_tenant_id_fkey;
ALTER TABLE widget_executions ADD CONSTRAINT widget_executions_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES users(id) ON DELETE CASCADE;

DROP TRIGGER users_register_tenant ON users;
DROP TRIGGER organizations_register_tenant ON organizations;
DROP TRIGGER organizations_require_empty_workspace ON organizations;
DROP FUNCTION register_personal_tenant();
DROP FUNCTION register_organization_tenant();
DROP FUNCTION reject_nonempty_workspace_deletion();
DROP TABLE tenants;
COMMIT;
