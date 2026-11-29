BEGIN;
SET LOCAL lock_timeout = '5s';

-- Restore the pre-24 deletion guard; cleanup already performed by successful
-- organization deletions cannot be undone by this rollback.
CREATE OR REPLACE FUNCTION reject_nonempty_workspace_deletion() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    has_optional_resources boolean := false;
    resource_table text;
BEGIN
    PERFORM id FROM tenants WHERE id = OLD.id FOR UPDATE;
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
        EXISTS (SELECT 1 FROM device_metrics WHERE tenant_id = OLD.id::text) OR
        EXISTS (SELECT 1 FROM device_metrics_hourly WHERE tenant_id = OLD.id::text)
    THEN
        RAISE EXCEPTION 'workspace must be empty before organization deletion' USING ERRCODE = '23503';
    END IF;
    RETURN OLD;
END;
$$;
COMMIT;
