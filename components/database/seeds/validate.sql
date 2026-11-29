-- Read-only assertions for an UNEDITED fresh fixture in disposable PostgreSQL.
-- Run with psql -X -v ON_ERROR_STOP=1 after migrations and seed.sql twice.
BEGIN;
SET TRANSACTION READ ONLY;

DO $$
BEGIN
    IF (SELECT count(*) FROM users WHERE username IN ('alex','demo-admin','demo-operator','demo-viewer')) <> 4 THEN
        RAISE EXCEPTION 'missing/ambiguous demo accounts';
    END IF;
    IF EXISTS (SELECT 1 FROM users u LEFT JOIN tenants t ON t.id=u.id AND t.user_id=u.id
        WHERE u.username IN ('alex','demo-admin','demo-operator','demo-viewer') AND t.id IS NULL)
        OR EXISTS (SELECT 1 FROM organizations o LEFT JOIN tenants t ON t.id=o.id AND t.organization_id=o.id
        WHERE o.id IN ('de000002-0000-4000-8000-000000000001','de000002-0000-4000-8000-000000000002') AND t.id IS NULL) THEN
        RAISE EXCEPTION 'tenant triggers did not register fixture owners';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM users u JOIN organization_members m ON m.user_id=u.id
        WHERE u.username='demo-admin' AND u.role='ADMIN' AND m.role='VIEWER'
        AND m.organization_id='de000002-0000-4000-8000-000000000001')
        OR NOT EXISTS (SELECT 1 FROM users u JOIN organization_members m ON m.user_id=u.id
        WHERE u.username='demo-viewer' AND u.role='VIEWER' AND m.role='OPERATOR'
        AND m.organization_id='de000002-0000-4000-8000-000000000001') THEN
        RAISE EXCEPTION 'global/workspace role separation examples missing';
    END IF;
    IF (SELECT count(DISTINCT status) FROM devices WHERE id::text LIKE 'de000020-%') <> 4 THEN
        RAISE EXCEPTION 'missing device status coverage';
    END IF;
    IF EXISTS (SELECT 1 FROM devices d JOIN data_models m ON m.id=d.data_model_id
        WHERE d.id::text LIKE 'de000020-%' AND d.tenant_id<>m.tenant_id)
        OR EXISTS (SELECT 1 FROM widget_devices l JOIN widgets w ON w.id=l.widget_id JOIN devices d ON d.id=l.device_id
        WHERE w.id::text LIKE 'de000030-%' AND w.tenant_id<>d.tenant_id)
        OR EXISTS (SELECT 1 FROM dashboard_widgets w JOIN dashboard_layouts l ON l.id=w.dashboard_layout_id
        LEFT JOIN devices d ON d.id=w.device_id WHERE w.id::text LIKE 'de000041-%'
        AND (w.tenant_id<>l.tenant_id OR w.tenant_id<>d.tenant_id OR w.config->>'deviceId'<>w.device_id::text)) THEN
        RAISE EXCEPTION 'cross-tenant model/widget/dashboard reference';
    END IF;
    IF EXISTS (SELECT 1 FROM alert_rules r JOIN devices d ON d.id=r.device_id
        WHERE r.id::text LIKE 'de000050-%' AND r.tenant_id<>d.tenant_id)
        OR EXISTS (SELECT 1 FROM alert_events e JOIN alert_rules r ON r.id=e.alert_rule_id
        WHERE e.id::text LIKE 'de000053-%' AND (e.tenant_id<>r.tenant_id OR e.device_id<>r.device_id))
        OR EXISTS (SELECT 1 FROM automation_rules r JOIN devices d ON d.id=r.device_id
        WHERE r.id::text LIKE 'de000060-%' AND r.tenant_id<>d.tenant_id)
        OR EXISTS (SELECT 1 FROM rule_actions a JOIN automation_rules r ON r.id=a.rule_id
        LEFT JOIN devices d ON d.id=a.target_device_id LEFT JOIN integrations x ON x.id=a.integration_id
        WHERE r.id::text LIKE 'de000060-%' AND (r.tenant_id<>d.tenant_id OR r.tenant_id<>x.tenant_id)) THEN
        RAISE EXCEPTION 'cross-tenant rule/action reference';
    END IF;
    IF EXISTS (SELECT 1 FROM widget_executions e JOIN widgets w ON w.id=e.widget_id
        WHERE e.id::text LIKE 'de000110-%' AND e.tenant_id<>w.tenant_id)
        OR EXISTS (SELECT 1 FROM device_simulators s JOIN devices d ON d.id=s.device_id
        WHERE s.id::text LIKE 'de000090-%' AND s.tenant_id<>d.tenant_id) THEN
        RAISE EXCEPTION 'cross-tenant execution/simulator reference';
    END IF;
    IF EXISTS (
        WITH RECURSIVE ancestry AS (
            SELECT id,parent_id,ARRAY[id] AS path,false AS cycle FROM device_groups WHERE id::text LIKE 'de000080-%'
            UNION ALL
            SELECT p.id,p.parent_id,a.path||p.id,p.id=ANY(a.path)
            FROM ancestry a JOIN device_groups p ON p.id=a.parent_id WHERE NOT a.cycle
        ) SELECT 1 FROM ancestry WHERE cycle
    ) THEN
        RAISE EXCEPTION 'cyclic demo group hierarchy';
    END IF;
    IF EXISTS (SELECT 1 FROM device_metrics m JOIN devices d ON d.id=m.device_id
        WHERE m.id LIKE 'development-seed:v1:%' AND m.tenant_id<>d.tenant_id::text)
        OR EXISTS (SELECT 1 FROM device_metrics_hourly m JOIN devices d ON d.id=m.device_id
        WHERE d.id::text LIKE 'de000020-%' AND (m.tenant_id<>d.tenant_id::text OR m.count_value<=0
        OR abs(m.avg_value*m.count_value-m.sum_value)>0.00001 OR m.min_value>m.avg_value OR m.avg_value>m.max_value)) THEN
        RAISE EXCEPTION 'metric tenant/aggregate inconsistency';
    END IF;
    IF (SELECT count(*) FROM device_metrics WHERE id LIKE 'development-seed:v1:%') <> 13860 THEN
        RAISE EXCEPTION 'unexpected bounded synthetic metric count';
    END IF;
    IF EXISTS (SELECT 1 FROM data_models m WHERE m.id::text LIKE 'de000010-%'
        AND NOT EXISTS (SELECT 1 FROM data_model_versions v WHERE v.data_model_id=m.id
        AND v.version_number=m.current_version AND v.schema=m.schema)) THEN
        RAISE EXCEPTION 'current model version does not match schema';
    END IF;
    IF (SELECT count(DISTINCT widget_type) FROM dashboard_widgets WHERE id::text LIKE 'de000041-%')<>5
        OR EXISTS (SELECT 1 FROM dashboard_widgets WHERE id::text LIKE 'de000041-%'
        AND ((widget_type='GAUGE' AND (NOT config ? 'minValue' OR NOT config ? 'maxValue'
        OR (config->>'minValue')::numeric >= (config->>'maxValue')::numeric))
        OR (widget_type IN ('LINE_CHART','STAT_CARD','TABLE') AND config->>'timeRange' NOT IN ('hour','day','week'))
        OR (widget_type='STAT_CARD' AND config->>'aggregation' NOT IN ('average','sum','min','max','count'))
        OR (widget_type='STATUS_INDICATOR' AND config->>'size' NOT IN ('small','medium','large')))) THEN
        RAISE EXCEPTION 'dashboard widget config contract mismatch';
    END IF;
    IF EXISTS (SELECT 1 FROM widgets WHERE id::text LIKE 'de000030-%'
        AND (status<>'INACTIVE' OR code='' OR workspace='' OR code ~* '(axios|fetch|window\.alert|setInterval)' OR last_executed_at IS NOT NULL))
        OR EXISTS (SELECT 1 FROM widget_executions WHERE id::text LIKE 'de000110-%'
        AND (status NOT IN ('FAILED','SUPERSEDED') OR submitted_at IS NOT NULL OR finished_at IS NULL
        OR output NOT LIKE '%Synthetic development seed%' OR message NOT LIKE '%Synthetic development seed%')) THEN
        RAISE EXCEPTION 'unsafe/misrepresented widget or execution fixture';
    END IF;
    IF EXISTS (SELECT 1 FROM alert_rules WHERE id::text LIKE 'de000050-%' AND enabled)
        OR EXISTS (SELECT 1 FROM automation_rules WHERE id::text LIKE 'de000060-%' AND enabled)
        OR EXISTS (SELECT 1 FROM integrations WHERE id::text LIKE 'de000070-%'
        AND (enabled OR endpoint !~ '^https://[^/]+\.invalid/'))
        OR EXISTS (SELECT 1 FROM device_simulators WHERE id::text LIKE 'de000090-%'
        AND (state='RUNNING' OR next_run_at IS NOT NULL)) THEN
        RAISE EXCEPTION 'fixture could auto-run jobs or call an external endpoint';
    END IF;
    IF (SELECT count(DISTINCT severity) FROM alert_rules WHERE id::text LIKE 'de000050-%')<>3
        OR (SELECT count(DISTINCT status) FROM alert_events WHERE id::text LIKE 'de000053-%')<>3
        OR (SELECT count(DISTINCT action_type) FROM rule_actions WHERE id::text LIKE 'de000062-%')<>4
        OR (SELECT count(DISTINCT type) FROM integrations WHERE id::text LIKE 'de000070-%')<>4
        OR (SELECT count(DISTINCT pattern) FROM device_simulators WHERE id::text LIKE 'de000090-%')<>4
        OR EXISTS (SELECT 1 FROM alert_notifications WHERE id::text LIKE 'de000052-%' AND type NOT IN ('email','webhook')) THEN
        RAISE EXCEPTION 'missing supported enum/channel coverage';
    END IF;
    IF EXISTS (SELECT 1 FROM devices WHERE id::text LIKE 'de000020-%'
        AND (client_cert IS NOT NULL OR client_cert_key IS NOT NULL OR client_cert_serial IS NOT NULL OR client_cert_expires_at IS NOT NULL)) THEN
        RAISE EXCEPTION 'seed must not fabricate certificate material';
    END IF;
    IF EXISTS (SELECT 1 FROM audit_logs WHERE id::text LIKE 'de000100-%'
        AND (details->>'source'<>'development-seed' OR details->>'synthetic'<>'true'))
        OR EXISTS (SELECT 1 FROM discovered_devices WHERE id::text LIKE 'de000091-%'
        AND (expires_at<=now() OR name NOT LIKE 'SYNTHETIC%' OR server<>'SYNTHETIC development-seed/1.0')) THEN
        RAISE EXCEPTION 'unlabelled synthetic history/discovery';
    END IF;
END;
$$;
COMMIT;
