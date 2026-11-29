BEGIN;
SET LOCAL lock_timeout = '5s';

-- Preserve every personal tenant UUID. Organizations get NEW, opt-in tenants;
-- no existing resource changes ownership and no personal data is shared.
CREATE TABLE tenants (
    id uuid PRIMARY KEY,
    user_id uuid UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    organization_id uuid UNIQUE REFERENCES organizations(id) ON DELETE CASCADE,
    CONSTRAINT tenants_owner_check CHECK (
        (user_id IS NOT NULL AND organization_id IS NULL AND id = user_id) OR
        (organization_id IS NOT NULL AND user_id IS NULL AND id = organization_id)
    )
);
INSERT INTO tenants (id, user_id) SELECT id, id FROM users;
INSERT INTO tenants (id, organization_id) SELECT id, id FROM organizations;

-- Compatible with existing registration/org creation binaries and transactions.
CREATE FUNCTION register_personal_tenant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO tenants (id, user_id) VALUES (NEW.id, NEW.id);
    RETURN NEW;
END;
$$;
CREATE TRIGGER users_register_tenant AFTER INSERT ON users
    FOR EACH ROW EXECUTE FUNCTION register_personal_tenant();
CREATE FUNCTION register_organization_tenant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO tenants (id, organization_id) VALUES (NEW.id, NEW.id);
    RETURN NEW;
END;
$$;
CREATE TRIGGER organizations_register_tenant AFTER INSERT ON organizations
    FOR EACH ROW EXECUTE FUNCTION register_organization_tenant();

-- An organization delete must not cascade through tenants and silently destroy
-- devices/widgets or leave their external Kubernetes workloads running.
CREATE FUNCTION reject_nonempty_workspace_deletion() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    has_optional_resources boolean := false;
    resource_table text;
BEGIN
    -- Block FK KEY SHARE locks held by concurrent resource inserts before the
    -- emptiness check. New inserts wait and then fail if deletion commits.
    PERFORM id FROM tenants WHERE id = OLD.id FOR UPDATE;
    -- Later additive migrations don't become hard dependencies of migration 21.
    FOREACH resource_table IN ARRAY ARRAY['device_groups', 'device_simulators', 'discovered_devices'] LOOP
        IF to_regclass(resource_table) IS NOT NULL THEN
            EXECUTE format('SELECT EXISTS (SELECT 1 FROM %I WHERE tenant_id = $1)', resource_table)
                INTO has_optional_resources USING OLD.id;
            IF has_optional_resources THEN
                RAISE EXCEPTION 'workspace must be empty before organization deletion' USING ERRCODE = '23503';
            END IF;
        END IF;
    END LOOP;
    IF
        EXISTS (SELECT 1 FROM devices WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM widgets WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM widget_executions WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM data_models WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM alert_rules WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM alert_events WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM dashboard_layouts WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM dashboard_widgets WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM automation_rules WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM integrations WHERE tenant_id = OLD.id) OR
        -- Audit rows intentionally retain historical workspace identifiers and
        -- do not have a tenant FK. They must not make deletion impossible.
        EXISTS (SELECT 1 FROM device_metrics WHERE tenant_id = OLD.id::text) OR
        EXISTS (SELECT 1 FROM device_metrics_hourly WHERE tenant_id = OLD.id::text)
    THEN
        RAISE EXCEPTION 'workspace must be empty before organization deletion' USING ERRCODE = '23503';
    END IF;
    RETURN OLD;
END;
$$;
CREATE TRIGGER organizations_require_empty_workspace BEFORE DELETE ON organizations
    FOR EACH ROW EXECUTE FUNCTION reject_nonempty_workspace_deletion();

-- Only resource ownership FKs change. Membership/owner/created_by/user actor
-- FKs MUST continue referencing users, not the tenant registry.
ALTER TABLE devices DROP CONSTRAINT tenant_id_fkey;
ALTER TABLE devices ADD CONSTRAINT tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;
ALTER TABLE widgets DROP CONSTRAINT tenant_id_fkey;
ALTER TABLE widgets ADD CONSTRAINT tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;
ALTER TABLE data_models DROP CONSTRAINT tenant_id_fkey;
ALTER TABLE data_models ADD CONSTRAINT tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;
ALTER TABLE alert_rules DROP CONSTRAINT alert_rules_tenant_id_fkey;
ALTER TABLE alert_rules ADD CONSTRAINT alert_rules_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;
ALTER TABLE dashboard_layouts DROP CONSTRAINT dashboard_layouts_tenant_id_fkey;
ALTER TABLE dashboard_layouts ADD CONSTRAINT dashboard_layouts_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;
ALTER TABLE dashboard_widgets DROP CONSTRAINT dashboard_widgets_tenant_fkey;
ALTER TABLE dashboard_widgets ADD CONSTRAINT dashboard_widgets_tenant_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;
ALTER TABLE automation_rules DROP CONSTRAINT automation_rules_tenant_id_fkey;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;
ALTER TABLE integrations DROP CONSTRAINT integrations_tenant_id_fkey;
ALTER TABLE integrations ADD CONSTRAINT integrations_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;
ALTER TABLE widget_executions DROP CONSTRAINT widget_executions_tenant_id_fkey;
ALTER TABLE widget_executions ADD CONSTRAINT widget_executions_tenant_id_fkey FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE;

COMMIT;
