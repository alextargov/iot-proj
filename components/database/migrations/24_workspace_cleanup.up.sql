BEGIN;
SET LOCAL lock_timeout = '5s';

-- Preserve migration history. Expired discovery candidates and rollups whose
-- devices were deleted are invisible historical residue, not active resources.
CREATE OR REPLACE FUNCTION reject_nonempty_workspace_deletion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Serialize with FK-protected resource creation before checking emptiness.
    PERFORM id FROM tenants WHERE id = OLD.id FOR UPDATE;

    DELETE FROM device_metrics_hourly h
    WHERE h.tenant_id = OLD.id::text
      AND NOT EXISTS (
          SELECT 1 FROM devices d
          WHERE d.id = h.device_id AND d.tenant_id = OLD.id
      );

    IF
        EXISTS (SELECT 1 FROM device_groups WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM device_simulators WHERE tenant_id = OLD.id) OR
        EXISTS (SELECT 1 FROM discovered_devices WHERE tenant_id = OLD.id AND expires_at > CURRENT_TIMESTAMP) OR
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

    -- Tenant cascade removes expired candidates. Audit history deliberately
    -- retains the former workspace identifier without a tenant FK.
    RETURN OLD;
END;
$$;
COMMIT;
