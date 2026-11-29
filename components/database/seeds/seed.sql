-- DEVELOPMENT ONLY. Explicit opt-in: RUN_SEEDS=true (see /DEMO_DATA.md).
-- Requires migrations 1..25. Never use this fixture against production.
-- Editable rows are insert-only. Only reserved synthetic metric IDs and SSDP
-- candidate timestamps refresh. No password/role/state/endpoint is reset.
BEGIN;
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
SET LOCAL timezone = 'UTC';

DO $$
BEGIN
    IF lower(coalesce(current_setting('iot.production', true), 'off')) IN ('true', 'on', '1') THEN
        RAISE EXCEPTION 'development seed is forbidden when iot.production is enabled';
    END IF;
    IF lower(coalesce(current_setting('iot.allow_demo_seed', true), 'off')) NOT IN ('true', 'on', '1') THEN
        RAISE EXCEPTION 'development seed requires explicit iot.allow_demo_seed=on session opt-in';
    END IF;
END;
$$;
-- Serialize fixture writers, not normal application transactions.
SELECT pg_advisory_xact_lock(7410520261129);

-- Stable reserved UUID namespace: de + six-digit kind, four-digit scope,
-- fixed version/variant, twelve-digit item. Temporary helpers leave no schema.
CREATE OR REPLACE FUNCTION pg_temp.demo_id(kind integer, scope integer, item integer)
RETURNS uuid LANGUAGE sql IMMUTABLE AS $$
    SELECT ('de' || lpad(kind::text, 6, '0') || '-' || lpad(scope::text, 4, '0') ||
            '-4000-8000-' || lpad(item::text, 12, '0'))::uuid;
$$;

DO $seed$
#variable_conflict use_variable
DECLARE
    -- Verified with golang.org/x/crypto/bcrypt.CompareHashAndPassword("pass").
    demo_hash text := '$2a$10$1dqVCplGrfZL.Tf.m5BgDebqkmA1umT2OY0d967qyQ0VctqMTjQFW';
    alex_id uuid;
    admin_id uuid;
    operator_id uuid;
    viewer_id uuid;
    lab_id uuid := pg_temp.demo_id(2, 0, 1);
    review_id uuid := pg_temp.demo_id(2, 0, 2);
    actor_id uuid;
    tenant uuid;
    model_id uuid;
    device_id uuid;
    widget_id uuid;
    rule_id uuid;
    layout_id uuid;
    inserted_id uuid;
    scope integer;
    i integer;
    j integer;
    k integer;
    model_count integer;
    device_count integer;
    model_no integer;
    device_no integer;
    group_no integer;
    model_names text[] := ARRAY['Climate Sensor', 'Dimmable Light', 'Energy Monitor', 'Presence Sensor', 'Contact Sensor'];
    device_names text[] := ARRAY['Living Room Thermostat', 'Bedroom Thermostat', 'Kitchen Light', 'Power Meter',
        'Garage Sensor', 'Bathroom Humidity Sensor', 'Outdoor Weather Station', 'Office Light',
        'Solar Panel Monitor', 'Workshop Motion Sensor', 'Front Door Contact', 'Provisioning Bench Sensor'];
    model_numbers integer[] := ARRAY[1,1,2,3,1,1,1,2,3,4,5,1];
    statuses text[] := ARRAY['ACTIVE','ACTIVE','ACTIVE','ACTIVE','UNREACHABLE','ACTIVE','ACTIVE','ACTIVE','ACTIVE','ERROR','ACTIVE','INITIAL'];
    rooms text[] := ARRAY['living-room','bedroom','kitchen','utility','garage','bathroom','outdoor','office','roof','workshop','entry','bench'];
    schema_doc jsonb;
    previous_schema jsonb;
    auth_doc jsonb;
    cfg jsonb;
    title text;
    metric text;
    unit_name text;
    widget_type text;
    event_status text;
    metric_base double precision;
    metric_amplitude double precision;
    sample_value double precision;
    sample_time timestamp;
    demo_code text;
    demo_xml text;
    cron text;
BEGIN
    -- username is not constrained unique in the legacy schema. Resolve by name
    -- first and refuse ambiguity; never hijack or reset an existing account.
    IF EXISTS (SELECT username FROM users WHERE username IN ('alex','demo-admin','demo-operator','demo-viewer')
               GROUP BY username HAVING count(*) > 1) THEN
        RAISE EXCEPTION 'ambiguous demo username; resolve duplicate users before development seeding';
    END IF;
    IF EXISTS (
        SELECT 1 FROM users u JOIN (VALUES
            ('f7e39a3d-2229-49e0-86aa-b359730f45ec'::uuid,'alex'),
            (pg_temp.demo_id(1,0,1),'demo-admin'),
            (pg_temp.demo_id(1,0,2),'demo-operator'),
            (pg_temp.demo_id(1,0,3),'demo-viewer')
        ) AS expected(id,username) ON u.id=expected.id OR u.username=expected.username
        WHERE u.id<>expected.id OR u.username<>expected.username
    ) THEN
        RAISE EXCEPTION 'reserved demo username/UUID collision; no accounts were changed';
    END IF;
    INSERT INTO users (id, username, password, role, created_at, updated_at)
    SELECT 'f7e39a3d-2229-49e0-86aa-b359730f45ec', 'alex', demo_hash, 'ADMIN', now(), now()
    WHERE NOT EXISTS (SELECT 1 FROM users WHERE username = 'alex')
    ON CONFLICT (id) DO NOTHING;
    FOR i IN 1..3 LOOP
        INSERT INTO users (id, username, password, role, created_at, updated_at)
        SELECT pg_temp.demo_id(1, 0, i),
               (ARRAY['demo-admin','demo-operator','demo-viewer'])[i], demo_hash,
               (ARRAY['ADMIN','OPERATOR','VIEWER'])[i], now(), now()
        WHERE NOT EXISTS (SELECT 1 FROM users WHERE username = (ARRAY['demo-admin','demo-operator','demo-viewer'])[i])
        ON CONFLICT (id) DO NOTHING;
    END LOOP;
    SELECT id INTO STRICT alex_id FROM users WHERE username = 'alex';
    SELECT id INTO STRICT admin_id FROM users WHERE username = 'demo-admin';
    SELECT id INTO STRICT operator_id FROM users WHERE username = 'demo-operator';
    SELECT id INTO STRICT viewer_id FROM users WHERE username = 'demo-viewer';
    -- Migration 21 AFTER INSERT triggers register personal/organization tenants.
    -- Only populate memberships for a NEW organization. Even removal of all
    -- members is preserved; no reseed can silently restore authorization.
    FOR i IN 1..2 LOOP
        tenant := CASE i WHEN 1 THEN lab_id ELSE review_id END;
        inserted_id := NULL;
        INSERT INTO organizations (id,name,owner_user_id,created_at,updated_at)
        VALUES (tenant,CASE i WHEN 1 THEN 'Demo Smart Building' ELSE 'Demo Read-only Review' END,
            CASE i WHEN 1 THEN alex_id ELSE admin_id END,now(),now())
        ON CONFLICT (id) DO NOTHING RETURNING id INTO inserted_id;
        IF EXISTS (SELECT 1 FROM organizations WHERE id=tenant AND owner_user_id <> CASE i WHEN 1 THEN alex_id ELSE admin_id END) THEN
            RAISE EXCEPTION 'reserved demo organization ID has a different owner';
        END IF;
        IF inserted_id IS NOT NULL THEN
            FOR j IN 1..4 LOOP
                INSERT INTO organization_members (id, organization_id, user_id, role, created_at)
                VALUES (pg_temp.demo_id(3, i, j), tenant,
                    (ARRAY[alex_id,admin_id,operator_id,viewer_id])[j],
                    CASE i WHEN 1 THEN (ARRAY['ADMIN','VIEWER','OPERATOR','OPERATOR'])[j]
                           ELSE (ARRAY['OPERATOR','ADMIN','VIEWER','VIEWER'])[j] END, now())
                ON CONFLICT DO NOTHING;
            END LOOP;
        END IF;
    END LOOP;

    -- Full showcase in Alex's personal workspace and the Smart Building team.
    -- Small distinct workspaces make the isolation/role tour obvious.
    FOR scope IN 1..6 LOOP
        tenant := (ARRAY[alex_id,lab_id,review_id,operator_id,viewer_id,admin_id])[scope];
        actor_id := CASE scope WHEN 2 THEN alex_id WHEN 3 THEN admin_id ELSE tenant END;
        model_count := CASE WHEN scope <= 2 THEN 5 ELSE 1 END;
        device_count := CASE WHEN scope <= 2 THEN 12 WHEN scope = 3 THEN 4 ELSE 1 END;
        FOR i IN 1..model_count LOOP
            model_id := pg_temp.demo_id(10, scope, i);
            schema_doc := CASE i
                WHEN 1 THEN '{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","additionalProperties":false,"required":["temperature","humidity"],"properties":{"temperature":{"type":"number","minimum":-40,"maximum":85,"unit":"°C"},"humidity":{"type":"number","minimum":0,"maximum":100,"unit":"%"},"battery_level":{"type":"integer","minimum":0,"maximum":100,"unit":"%"}}}'::jsonb
                WHEN 2 THEN '{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","additionalProperties":false,"required":["state","brightness"],"properties":{"state":{"type":"boolean"},"brightness":{"type":"integer","minimum":0,"maximum":100,"unit":"%"},"mode":{"type":"string","enum":["manual","scheduled","eco"]}}}'::jsonb
                WHEN 3 THEN '{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","additionalProperties":false,"required":["power","voltage"],"properties":{"power":{"type":"number","minimum":0,"maximum":10000,"unit":"W"},"voltage":{"type":"number","minimum":0,"maximum":260,"unit":"V"},"current":{"type":"number","minimum":0,"maximum":50,"unit":"A"}}}'::jsonb
                WHEN 4 THEN '{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","additionalProperties":false,"required":["motion_detected"],"properties":{"motion_detected":{"type":"boolean"},"last_motion_at":{"type":"string","format":"date-time"},"battery_level":{"type":"integer","minimum":0,"maximum":100,"unit":"%"}}}'::jsonb
                ELSE '{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","additionalProperties":false,"required":["is_open","battery_level"],"properties":{"is_open":{"type":"boolean"},"battery_level":{"type":"integer","minimum":0,"maximum":100,"unit":"%"},"location":{"type":"string","minLength":1,"maxLength":64}}}'::jsonb
            END;
            IF EXISTS (SELECT 1 FROM data_models WHERE id = model_id AND tenant_id <> tenant) THEN
                RAISE EXCEPTION 'reserved demo model belongs to another tenant';
            END IF;
            inserted_id := NULL;
            INSERT INTO data_models (id, tenant_id, name, description, schema, current_version, created_at, updated_at)
            VALUES (model_id, tenant, 'Demo ' || model_names[i], 'Development showcase: constrained JSON Schema; synthetic data only.',
                schema_doc, CASE i WHEN 1 THEN 3 ELSE 2 END, now() - interval '14 days', now() - interval '1 day')
            ON CONFLICT (id) DO NOTHING RETURNING id INTO inserted_id;
            -- Never restore removed versions or alter edited schemas.
            IF inserted_id IS NOT NULL THEN
                FOR j IN 1..CASE i WHEN 1 THEN 3 ELSE 2 END LOOP
                    previous_schema := schema_doc;
                    IF i = 1 AND j = 1 THEN
                        previous_schema := jsonb_set(schema_doc #- '{properties,battery_level}', '{properties,temperature}', '{"type":"number","unit":"°C"}');
                    ELSIF i = 1 AND j = 2 THEN
                        previous_schema := schema_doc #- '{properties,battery_level}';
                    ELSIF j = 1 THEN
                        previous_schema := schema_doc - 'additionalProperties';
                    END IF;
                    INSERT INTO data_model_versions (id, data_model_id, version_number, schema, change_description, created_at, created_by)
                    VALUES (pg_temp.demo_id(11, scope, i * 10 + j), model_id, j, previous_schema,
                        '[Synthetic development seed] ' || CASE j WHEN 1 THEN 'Initial schema' WHEN 2 THEN 'Add numeric constraints / reject unknown fields' ELSE 'Add optional battery_level' END,
                        now() - (15 - j * 4) * interval '1 day', actor_id);
                END LOOP;
            END IF;
        END LOOP;

        FOR i IN 1..device_count LOOP
            device_id := pg_temp.demo_id(20, scope, i);
            model_no := CASE WHEN scope <= 2 THEN model_numbers[i] ELSE 1 END;
            model_id := pg_temp.demo_id(10, scope, model_no);
            IF NOT EXISTS (SELECT 1 FROM data_models WHERE id = model_id AND tenant_id = tenant) THEN CONTINUE; END IF;
            IF EXISTS (SELECT 1 FROM devices WHERE id = device_id AND tenant_id <> tenant) THEN
                RAISE EXCEPTION 'reserved demo device belongs to another tenant';
            END IF;
            -- Go Auth uses CredentialForDevice with Basic/Oauth/BearerToken.
            -- All values below are conspicuous synthetic placeholders, not secrets.
            auth_doc := CASE i
                WHEN 1 THEN '{"CredentialForDevice":{"Basic":{"Username":"DEMO_ONLY","Password":"DEMO_NOT_A_SECRET"}}}'::jsonb
                WHEN 3 THEN '{"CredentialForDevice":{"BearerToken":{"Token":"DEMO_NOT_A_REAL_DEVICE_TOKEN"}}}'::jsonb
                WHEN 8 THEN '{"CredentialForDevice":{"Oauth":{"ClientID":"DEMO_CLIENT","ClientSecret":"DEMO_NOT_A_SECRET","URL":"https://oauth.demo.invalid/token"}}}'::jsonb
                ELSE '{}'::jsonb END;
            inserted_id := NULL;
            INSERT INTO devices (id, tenant_id, name, description, status, data_model_id, tags, auth, communication_token, created_at, updated_at)
            VALUES (device_id, tenant,
                CASE WHEN scope <= 2 THEN 'Demo ' || device_names[i]
                     WHEN scope = 3 THEN 'Demo Review Sensor ' || i ELSE 'Demo Personal Sensor' END,
                'Synthetic development fixture; no real hardware. Reserved documentation endpoint; do not trust connection status as a live probe.',
                (CASE WHEN scope <= 2 THEN statuses[i] WHEN scope = 3 THEN (ARRAY['ACTIVE','INITIAL','UNREACHABLE','ERROR'])[i] ELSE 'ACTIVE' END)::device_status,
                model_id, jsonb_build_array('demo','synthetic',rooms[i],lower(replace(model_names[model_no], ' ', '-'))), auth_doc,
                CASE WHEN scope = 1 AND i = 1 THEN repeat('de',32) ELSE NULL END,
                now() - interval '10 days' + i * interval '1 minute', now() - interval '1 day')
            ON CONFLICT (id) DO NOTHING RETURNING id INTO inserted_id;
            IF inserted_id IS NOT NULL THEN
                INSERT INTO hosts (id, device_id, url, turn_on_endpoint, turn_off_endpoint)
                VALUES (pg_temp.demo_id(21, scope, i), device_id, 'http://192.0.2.' || (scope * 20 + i) || ':8080',
                    CASE WHEN i IN (1,3,8) THEN '/demo/on' ELSE NULL END,
                    CASE WHEN i IN (1,3,8) THEN '/demo/off' ELSE NULL END);
            END IF;

            -- Seven days of samples: one per hour plus 12 five-minute points
            -- in the latest hour. Equal timestamps across series align charts.
            -- 180 fixed IDs per metric; reruns never append a growing history.
            FOR j IN 1..CASE model_no WHEN 1 THEN 3 WHEN 2 THEN 1 WHEN 3 THEN 3 ELSE 1 END LOOP
                metric := CASE model_no
                    WHEN 1 THEN (ARRAY['temperature','humidity','battery_level'])[j]
                    WHEN 2 THEN 'brightness'
                    WHEN 3 THEN (ARRAY['power','voltage','current'])[j]
                    ELSE 'battery_level' END;
                unit_name := CASE metric WHEN 'temperature' THEN '°C' WHEN 'power' THEN 'W' WHEN 'voltage' THEN 'V' WHEN 'current' THEN 'A' ELSE '%' END;
                metric_base := CASE metric WHEN 'temperature' THEN 21 + (i % 4) WHEN 'humidity' THEN 45 + (i % 4) * 3
                    WHEN 'power' THEN CASE i WHEN 9 THEN 1600 ELSE 950 END WHEN 'voltage' THEN CASE i WHEN 9 THEN 49 ELSE 230 END
                    WHEN 'current' THEN 4.1 WHEN 'brightness' THEN 60 ELSE 89 END;
                metric_amplitude := CASE metric WHEN 'temperature' THEN 2.4 WHEN 'humidity' THEN 8 WHEN 'power' THEN 450
                    WHEN 'voltage' THEN 1.8 WHEN 'current' THEN 1.5 WHEN 'brightness' THEN 35 ELSE 3 END;
                FOR k IN 0..179 LOOP
                    sample_time := CASE WHEN k < 12 THEN now() - interval '2 minutes' - k * interval '5 minutes'
                        ELSE date_trunc('hour', now()) - (k - 11) * interval '1 hour' + interval '20 minutes' END;
                    -- Inactive/error devices intentionally have stale telemetry.
                    IF (scope <= 2 AND i IN (5,10,12)) OR (scope = 3 AND i > 1) THEN
                        sample_time := sample_time - interval '2 days';
                    END IF;
                    sample_value := round((metric_base + metric_amplitude * sin(k * pi() / 12 + i / 3.0))::numeric, 2)::double precision;
                    IF metric IN ('brightness','battery_level') THEN sample_value := round(sample_value); END IF;
                    INSERT INTO device_metrics (id, device_id, tenant_id, metric_name, metric_value, unit, recorded_at, created_at)
                    VALUES ('development-seed:v1:' || device_id || ':' || metric || ':' || lpad(k::text,3,'0'),
                        device_id, tenant::text, metric, sample_value, unit_name, sample_time, sample_time)
                    ON CONFLICT (id) DO UPDATE SET recorded_at = EXCLUDED.recorded_at, created_at = EXCLUDED.created_at
                    WHERE device_metrics.device_id = EXCLUDED.device_id AND device_metrics.tenant_id = EXCLUDED.tenant_id
                        AND device_metrics.metric_name = EXCLUDED.metric_name;
                END LOOP;
            END LOOP;
            -- Rollups have no synthetic ID/provenance column. Initialize only
            -- with a NEW device, never replace a user/worker-owned bucket.
            IF inserted_id IS NOT NULL THEN
                INSERT INTO device_metrics_hourly (device_id, tenant_id, metric_name, bucket, sum_value, count_value, min_value, max_value, avg_value, unit, updated_at)
                SELECT device_id, tenant::text, m.metric_name, date_trunc('hour', m.recorded_at), sum(m.metric_value), count(*),
                    min(m.metric_value), max(m.metric_value), avg(m.metric_value), max(m.unit), now()
                FROM device_metrics m WHERE m.device_id = device_id AND m.tenant_id = tenant::text
                    AND m.id LIKE 'development-seed:v1:%'
                GROUP BY m.metric_name, date_trunc('hour', m.recorded_at)
                ON CONFLICT ON CONSTRAINT device_metrics_hourly_pkey DO NOTHING;
            END IF;
        END LOOP;

        -- Root -> floor -> room hierarchy; memberships are only added to NEW
        -- groups, so edits/removals are not restored by subsequent seed runs.
        FOR i IN 1..CASE WHEN scope <= 2 THEN 5 ELSE 1 END LOOP
            inserted_id := NULL;
            INSERT INTO device_groups (id, tenant_id, name, description, parent_id)
            SELECT pg_temp.demo_id(80, scope, i), tenant,
                (ARRAY['Demo Building','Demo Ground Floor','Demo Living Room','Demo First Floor','Demo Energy & Roof'])[i],
                'Synthetic development hierarchy; groups never change device ownership.',
                CASE i WHEN 1 THEN NULL WHEN 3 THEN pg_temp.demo_id(80,scope,2) ELSE pg_temp.demo_id(80,scope,1) END
            WHERE i = 1 OR EXISTS (SELECT 1 FROM device_groups WHERE id = CASE i WHEN 3 THEN pg_temp.demo_id(80,scope,2) ELSE pg_temp.demo_id(80,scope,1) END AND tenant_id = tenant)
            ON CONFLICT (id) DO NOTHING RETURNING id INTO inserted_id;
            IF inserted_id IS NOT NULL THEN
                FOR j IN 1..device_count LOOP
                    group_no := CASE WHEN scope > 2 THEN 1 WHEN j = 1 THEN 3 WHEN j IN (4,7,9) THEN 5 WHEN j IN (2,8) THEN 4 ELSE 2 END;
                    IF group_no = i AND EXISTS (SELECT 1 FROM devices WHERE id = pg_temp.demo_id(20,scope,j) AND tenant_id = tenant) THEN
                        INSERT INTO device_group_devices (tenant_id, group_id, device_id)
                        VALUES (tenant, inserted_id, pg_temp.demo_id(20,scope,j)) ON CONFLICT DO NOTHING;
                    END IF;
                END LOOP;
            END IF;
        END LOOP;

        -- Every workspace has a real configured dashboard, not an empty shell.
        FOR i IN 1..CASE WHEN scope <= 2 THEN 3 ELSE 1 END LOOP
            layout_id := pg_temp.demo_id(40, scope, i);
            inserted_id := NULL;
            INSERT INTO dashboard_layouts (id, tenant_id, name, description, is_default, refresh_interval_seconds, created_at, updated_at)
            SELECT layout_id, tenant, (ARRAY['Demo Overview','Demo Energy','Demo Climate'])[i],
                'Synthetic readings. Dashboard refresh reads the API; it does not contact hardware.',
                i = 1 AND NOT EXISTS (SELECT 1 FROM dashboard_layouts WHERE tenant_id = tenant AND is_default),
                CASE i WHEN 2 THEN 60 ELSE 30 END, now(), now()
            ON CONFLICT (id) DO NOTHING RETURNING id INTO inserted_id;
            IF inserted_id IS NULL THEN CONTINUE; END IF;
            FOR j IN 1..CASE WHEN i = 1 THEN 8 ELSE 5 END LOOP
                widget_type := (ARRAY['GAUGE','STATUS_INDICATOR','STAT_CARD','LINE_CHART','TABLE','STATUS_INDICATOR','STATUS_INDICATOR','STATUS_INDICATOR'])[j];
                device_no := CASE WHEN scope > 2 THEN CASE WHEN scope = 3 AND j IN (6,7,8) THEN j - 4 ELSE 1 END
                    WHEN i = 2 THEN 4 WHEN i = 3 THEN 6 WHEN j = 6 THEN 12 WHEN j = 7 THEN 5 WHEN j = 8 THEN 10 ELSE 1 END;
                device_id := pg_temp.demo_id(20, scope, device_no);
                IF NOT EXISTS (SELECT 1 FROM devices WHERE id = device_id AND tenant_id = tenant) THEN CONTINUE; END IF;
                metric := CASE i WHEN 2 THEN 'power' WHEN 3 THEN 'humidity' ELSE 'temperature' END;
                unit_name := CASE i WHEN 2 THEN 'W' WHEN 3 THEN '%' ELSE '°C' END;
                cfg := jsonb_build_object('deviceId',device_id);
                title := CASE widget_type WHEN 'GAUGE' THEN 'Demo Current ' || metric WHEN 'LINE_CHART' THEN 'Demo ' || metric || ' History'
                    WHEN 'TABLE' THEN 'Demo Recent Readings' WHEN 'STAT_CARD' THEN 'Demo Weekly Average ' || metric
                    ELSE 'Demo Device Status ' || device_no END;
                CASE widget_type
                    WHEN 'GAUGE' THEN cfg := cfg || jsonb_build_object('metricName',metric,'minValue',0,'maxValue',CASE i WHEN 2 THEN 3000 WHEN 3 THEN 100 ELSE 40 END,
                        'unit',unit_name,'decimals',1,'thresholds',jsonb_build_array(jsonb_build_object('value',CASE i WHEN 2 THEN 1800 WHEN 3 THEN 70 ELSE 28 END,'color','#ff9800'),
                        jsonb_build_object('value',CASE i WHEN 2 THEN 2500 WHEN 3 THEN 85 ELSE 35 END,'color','#f44336')));
                    WHEN 'LINE_CHART' THEN cfg := cfg || jsonb_build_object('metricNames',jsonb_build_array(metric),'timeRange',CASE i WHEN 3 THEN 'week' ELSE 'day' END,'showLegend',true);
                    WHEN 'STAT_CARD' THEN cfg := cfg || jsonb_build_object('metricName',metric,'aggregation','average','timeRange','week','unit',unit_name,'decimals',1);
                    WHEN 'STATUS_INDICATOR' THEN cfg := cfg || jsonb_build_object('size','medium','showLabel',true);
                    WHEN 'TABLE' THEN cfg := cfg || jsonb_build_object('metricName',metric,'timeRange','hour','limit',12);
                END CASE;
                INSERT INTO dashboard_widgets (id, dashboard_layout_id, tenant_id, widget_type, title, grid_x, grid_y, grid_cols, grid_rows, device_id, metric_name, config, created_at, updated_at)
                VALUES (pg_temp.demo_id(41,scope,i * 100 + j),layout_id,tenant,widget_type::dashboard_widget_type,title,
                    CASE WHEN j <= 3 THEN (j-1)*4 WHEN j <= 5 THEN (j-4)*6 ELSE (j-6)*4 END,
                    CASE WHEN j <= 3 THEN 0 WHEN j <= 5 THEN 2 ELSE 5 END,
                    CASE WHEN j IN (4,5) THEN 6 ELSE 4 END,CASE WHEN j IN (4,5) THEN 3 ELSE 2 END,
                    device_id,CASE WHEN widget_type = 'STATUS_INDICATOR' THEN NULL ELSE metric END,cfg,now(),now());
            END LOOP;
        END LOOP;

        IF scope > 2 THEN CONTINUE; END IF;

        -- All connectors are disabled. .invalid is reserved and non-resolving.
        FOR i IN 1..4 LOOP
            INSERT INTO integrations (id,tenant_id,name,type,endpoint,auth_token,config,enabled,created_at,updated_at)
            VALUES (pg_temp.demo_id(70,scope,i),tenant,'Demo ' || (ARRAY['Webhook','IFTTT','Home Assistant','Generic HTTP'])[i] || ' (disabled)',
                (ARRAY['WEBHOOK','IFTTT','HOME_ASSISTANT','GENERIC_HTTP'])[i],
                (ARRAY['https://webhook.demo.invalid/events','https://ifttt.demo.invalid/trigger/demo','https://home-assistant.demo.invalid/api/events/demo','https://http.demo.invalid/ingest'])[i],
                'DEMO_SYNTHETIC_TOKEN_NOT_VALID',jsonb_build_object('source','development-seed','synthetic',true,'method','POST'),false,now(),now())
            ON CONFLICT (id) DO NOTHING;
        END LOOP;

        FOR i IN 1..4 LOOP
            widget_id := pg_temp.demo_id(30,scope,i);
            device_no := (ARRAY[1,4,3,6])[i];
            device_id := pg_temp.demo_id(20,scope,device_no);
            IF NOT EXISTS (SELECT 1 FROM devices WHERE id = device_id AND tenant_id = tenant) THEN CONTINUE; END IF;
            title := (ARRAY['Demo Climate Starter','Demo Daily Energy Report','Demo Manual Light Starter','Demo Humidity Starter'])[i];
            cron := (ARRAY['*/5 * * * *','0 8 * * *',NULL,'*/15 * * * *'])[i];
            -- Standard variables/text/math blocks work in Blockly and Node.
            -- Avoid text_print (its browser window.alert is unavailable in Node).
            -- No axios, API keys, timers, mutations, or network effects.
            demo_code := E'var demoMessage, demoTotal;\n\ndemoMessage = ' || quote_literal(title || ': local-only example.') || E';\ndemoTotal = 22 + 24;\n';
            demo_xml := '<xml xmlns="https://developers.google.com/blockly/xml"><variables><variable id="demo-message">demoMessage</variable><variable id="demo-total">demoTotal</variable></variables><block type="variables_set" id="demo-set-' || scope || '-' || i || '" x="32" y="32"><field name="VAR" id="demo-message">demoMessage</field><value name="VALUE"><shadow type="text"><field name="TEXT">' || title || ': local-only example.</field></shadow></value><next><block type="variables_set"><field name="VAR" id="demo-total">demoTotal</field><value name="VALUE"><block type="math_arithmetic"><field name="OP">ADD</field><value name="A"><shadow type="math_number"><field name="NUM">22</field></shadow></value><value name="B"><shadow type="math_number"><field name="NUM">24</field></shadow></value></block></value></block></next></block></xml>';
            inserted_id := NULL;
            INSERT INTO widgets (id,tenant_id,name,description,status,schedule,last_executed_at,code,workspace,created_at,updated_at)
            VALUES (widget_id,tenant,title,'Synthetic starter; INACTIVE, no automatic runs. Code only sets local variables and adds numbers. Save explicitly before running on a live dev cluster.',
                'INACTIVE',cron,NULL,demo_code,demo_xml,now() - interval '7 days',now())
            ON CONFLICT (id) DO NOTHING RETURNING id INTO inserted_id;
            IF inserted_id IS NULL THEN CONTINUE; END IF;
            INSERT INTO widget_devices (id,widget_id,device_id) VALUES (pg_temp.demo_id(31,scope,i),widget_id,device_id);
            IF i = 1 AND EXISTS (SELECT 1 FROM devices WHERE id = pg_temp.demo_id(20,scope,2) AND tenant_id = tenant) THEN
                INSERT INTO widget_devices (id,widget_id,device_id) VALUES (pg_temp.demo_id(31,scope,11),widget_id,pg_temp.demo_id(20,scope,2));
            END IF;
            -- Only terminal statuses. READY participates in the reconciliation
            -- worker and is not a fake JavaScript-success result.
            FOR j IN 1..CASE i WHEN 1 THEN 24 ELSE 3 END LOOP
                INSERT INTO widget_executions (id,widget_id,tenant_id,status,trigger,created_at,updated_at,finished_at,submitted_at,message,output,source_code,workspace)
                VALUES (pg_temp.demo_id(110,scope,i*100+j),widget_id,tenant,
                    CASE WHEN j % 2 = 0 THEN 'SUPERSEDED' ELSE 'FAILED' END,(ARRAY['MANUAL','SCHEDULED','UPDATE'])[1+j%3],
                    now() - (j+1) * interval '3 hours',now() - (j+1) * interval '3 hours' + interval '2 minutes',
                    now() - (j+1) * interval '3 hours' + interval '2 minutes',NULL,
                    '[Synthetic development seed] ' || CASE WHEN j%2=0 THEN 'Example replaced run; never submitted to Kubernetes' ELSE 'Example build failure; not a real execution' END,
                    E'[Synthetic development seed; no real build/workload]\nsource=development-seed\nExample log retained for the execution-history UI.\n' ||
                        CASE WHEN j%2=0 THEN 'SUPERSEDED: illustrative replacement before submission.' ELSE 'FAILED: illustrative builder error; no deployment occurred.' END,
                    demo_code,demo_xml);
            END LOOP;
        END LOOP;

        -- Disabled alert rules: AND inside group 0, OR with group 1. Conditions
        -- demonstrate all comparison operators and all supported severities.
        FOR i IN 1..6 LOOP
            rule_id := pg_temp.demo_id(50,scope,i);
            device_no := CASE WHEN i <= 3 THEN 1 WHEN i <= 5 THEN 4 ELSE 3 END;
            device_id := pg_temp.demo_id(20,scope,device_no);
            IF NOT EXISTS (SELECT 1 FROM devices WHERE id = device_id AND tenant_id = tenant) THEN CONTINUE; END IF;
            inserted_id := NULL;
            INSERT INTO alert_rules (id,tenant_id,device_id,name,description,severity,enabled,cooldown_minutes,last_triggered_at,created_at,updated_at)
            VALUES (rule_id,tenant,device_id,(ARRAY['Demo Climate Advisory','Demo Heat & Humidity','Demo Critical Heat','Demo Power Spike','Demo Voltage Band','Demo Light Check'])[i],
                'Synthetic development alert, disabled. Events below are illustrative history, not notifications that were actually delivered.',
                (ARRAY['INFO','WARNING','CRITICAL','CRITICAL','WARNING','INFO'])[i],false,(ARRAY[60,30,15,15,30,120])[i],NULL,now(),now())
            ON CONFLICT (id) DO NOTHING RETURNING id INTO inserted_id;
            IF inserted_id IS NULL THEN CONTINUE; END IF;
            metric := CASE WHEN i<=3 THEN 'temperature' WHEN i=4 THEN 'power' WHEN i=5 THEN 'voltage' ELSE 'brightness' END;
            INSERT INTO alert_conditions (id,alert_rule_id,group_id,metric_name,operator,threshold)
            VALUES (pg_temp.demo_id(51,scope,i*10+1),rule_id,0,metric,
                (ARRAY['GTE','GT','GT','GT','LT','NE'])[i],(ARRAY[24,28,35,2000,220,0])[i]);
            IF i = 2 THEN
                INSERT INTO alert_conditions (id,alert_rule_id,group_id,metric_name,operator,threshold) VALUES
                    (pg_temp.demo_id(51,scope,i*10+2),rule_id,0,'humidity','GTE',65),
                    (pg_temp.demo_id(51,scope,i*10+3),rule_id,1,'temperature','LTE',16);
            ELSIF i = 5 THEN
                INSERT INTO alert_conditions (id,alert_rule_id,group_id,metric_name,operator,threshold) VALUES
                    (pg_temp.demo_id(51,scope,i*10+2),rule_id,1,'voltage','GT',240);
            ELSIF i = 6 THEN
                INSERT INTO alert_conditions (id,alert_rule_id,group_id,metric_name,operator,threshold) VALUES
                    (pg_temp.demo_id(51,scope,i*10+2),rule_id,1,'brightness','EQ',100);
            END IF;
            INSERT INTO alert_notifications (id,alert_rule_id,type,config) VALUES
                (pg_temp.demo_id(52,scope,i*10+1),rule_id,'email',jsonb_build_object('recipients',jsonb_build_array('operator@demo.invalid'),'subject','Synthetic demo alert (disabled)')),
                (pg_temp.demo_id(52,scope,i*10+2),rule_id,'webhook','{"url":"https://notifications.demo.invalid/alerts","method":"POST","headers":{"X-Demo-Source":"development-seed"}}');
            FOR j IN 1..6 LOOP
                event_status := (ARRAY['TRIGGERED','RESOLVED','ACKNOWLEDGED'])[1+(j-1)%3];
                INSERT INTO alert_events (id,alert_rule_id,device_id,tenant_id,triggered_values,status,triggered_at,resolved_at,created_at)
                VALUES (pg_temp.demo_id(53,scope,i*100+j),rule_id,device_id,tenant,
                    jsonb_build_object(metric,CASE WHEN i<=3 THEN 36.5 WHEN i=4 THEN 2350 WHEN i=5 THEN 245 ELSE 100 END,
                        'source','development-seed','synthetic',true),event_status,now() - (i*6+j)*interval '2 hours',
                    CASE WHEN event_status='RESOLVED' THEN now() - (i*6+j)*interval '2 hours' + interval '30 minutes' ELSE NULL END,now());
            END LOOP;
        END LOOP;

        FOR i IN 1..3 LOOP
            rule_id := pg_temp.demo_id(60,scope,i);
            device_id := pg_temp.demo_id(20,scope,1);
            IF NOT EXISTS (SELECT 1 FROM devices WHERE id=device_id AND tenant_id=tenant)
                OR NOT EXISTS (SELECT 1 FROM devices WHERE id=pg_temp.demo_id(20,scope,3) AND tenant_id=tenant)
                OR NOT EXISTS (SELECT 1 FROM integrations WHERE id=pg_temp.demo_id(70,scope,i) AND tenant_id=tenant) THEN CONTINUE; END IF;
            inserted_id := NULL;
            INSERT INTO automation_rules (id,tenant_id,device_id,name,description,enabled,cooldown_seconds,last_triggered_at,created_at,updated_at)
            VALUES (rule_id,tenant,device_id,(ARRAY['Demo Climate Response','Demo Advisory Delivery','Demo Evening Reset'])[i],
                'Disabled development example. Ordered actions show all action types; review endpoints and consent before enabling.',false,(ARRAY[300,900,120])[i],NULL,now(),now())
            ON CONFLICT (id) DO NOTHING RETURNING id INTO inserted_id;
            IF inserted_id IS NULL THEN CONTINUE; END IF;
            INSERT INTO rule_conditions (id,rule_id,group_id,metric_name,operator,threshold) VALUES
                (pg_temp.demo_id(61,scope,i*10+1),rule_id,0,'temperature','GT',28),
                (pg_temp.demo_id(61,scope,i*10+2),rule_id,0,'humidity','GTE',65),
                (pg_temp.demo_id(61,scope,i*10+3),rule_id,1,'temperature','LT',16);
            INSERT INTO rule_actions (id,rule_id,seq_order,action_type,target_device_id,operation,notification_type,notification_config,delay_seconds,integration_id) VALUES
                (pg_temp.demo_id(62,scope,i*10+1),rule_id,0,'DEVICE_OPERATION',pg_temp.demo_id(20,scope,3),'TURN_OFF',NULL,NULL,0,NULL),
                (pg_temp.demo_id(62,scope,i*10+2),rule_id,1,'DELAY',NULL,NULL,NULL,NULL,5,NULL),
                (pg_temp.demo_id(62,scope,i*10+3),rule_id,2,'NOTIFICATION',NULL,NULL,'email','{"recipients":["operator@demo.invalid"],"subject":"Synthetic demo rule (disabled)"}',0,NULL),
                (pg_temp.demo_id(62,scope,i*10+4),rule_id,3,'INTEGRATION',NULL,NULL,NULL,NULL,0,pg_temp.demo_id(70,scope,i));
            IF i=2 THEN
                INSERT INTO rule_actions (id,rule_id,seq_order,action_type,notification_type,notification_config,delay_seconds)
                VALUES (pg_temp.demo_id(62,scope,i*10+5),rule_id,4,'NOTIFICATION','webhook','{"url":"https://notifications.demo.invalid/rules","method":"POST"}',0);
            END IF;
        END LOOP;

        -- STOPPED/PAUSED only. No due time means no automatic telemetry worker.
        FOR i IN 1..4 LOOP
            device_no := (ARRAY[1,4,2,3])[i];
            device_id := pg_temp.demo_id(20,scope,device_no);
            IF NOT EXISTS (SELECT 1 FROM devices WHERE id=device_id AND tenant_id=tenant) THEN CONTINUE; END IF;
            INSERT INTO device_simulators (id,tenant_id,device_id,name,metric_name,unit,pattern,min_value,max_value,interval_seconds,period_seconds,simulate_operations,state,sample_count,last_run_at,next_run_at,last_error)
            VALUES (pg_temp.demo_id(90,scope,i),tenant,device_id,'Demo ' || (ARRAY['Constant Climate','Random Power','Sine Temperature','Step Brightness'])[i],
                (ARRAY['temperature','power','temperature','brightness'])[i],(ARRAY['°C','W','°C','%'])[i],
                (ARRAY['CONSTANT','RANDOM','SINE','STEP'])[i],(ARRAY[22,500,18,0])[i],(ARRAY[22,1800,26,100])[i],10,120,true,
                CASE WHEN i=3 THEN 'PAUSED' ELSE 'STOPPED' END,0,NULL,NULL,NULL)
            ON CONFLICT (id) DO NOTHING;
        END LOOP;
        FOR i IN 1..3 LOOP
            INSERT INTO discovered_devices (id,tenant_id,fingerprint,name,protocol,address,service_type,location,server,last_seen_at,expires_at)
            VALUES (pg_temp.demo_id(91,scope,i),tenant,'development-seed:ssdp:' || scope || ':' || i,
                'SYNTHETIC Demo SSDP Candidate ' || i,'SSDP','192.0.2.' || (180+scope*3+i),
                'urn:schemas-upnp-org:device:Basic:1','http://discovery.demo.invalid/device-' || i || '.xml',
                'SYNTHETIC development-seed/1.0',now(),now()+interval '1 hour')
            ON CONFLICT (id) DO UPDATE SET last_seen_at=EXCLUDED.last_seen_at,expires_at=EXCLUDED.expires_at
            WHERE discovered_devices.tenant_id=EXCLUDED.tenant_id AND discovered_devices.fingerprint=EXCLUDED.fingerprint
                AND discovered_devices.server='SYNTHETIC development-seed/1.0';
        END LOOP;

        -- >50 audit rows per main workspace for cursor pagination/filtering.
        -- Metadata never includes code, credentials, payloads, or raw errors.
        FOR i IN 1..72 LOOP
            INSERT INTO audit_logs (id,tenant_id,user_id,username,action,resource_type,resource_id,resource_name,details,ip_address,user_agent,status,error_message,created_at)
            SELECT pg_temp.demo_id(100,scope,i),tenant,actor_id,u.username,(ARRAY['CREATE','UPDATE','DELETE'])[1+(i-1)%3],
                (ARRAY['Device','Widget','DataModel','AlertRule','DashboardLayout','AutomationRule','Integration','DeviceGroup'])[1+(i-1)%8],
                CASE (i-1)%8 WHEN 0 THEN pg_temp.demo_id(20,scope,1) WHEN 1 THEN pg_temp.demo_id(30,scope,1)
                    WHEN 2 THEN pg_temp.demo_id(10,scope,1) WHEN 3 THEN pg_temp.demo_id(50,scope,1)
                    WHEN 4 THEN pg_temp.demo_id(40,scope,1) WHEN 5 THEN pg_temp.demo_id(60,scope,1)
                    WHEN 6 THEN pg_temp.demo_id(70,scope,1) ELSE pg_temp.demo_id(80,scope,1) END,
                'Synthetic development history example',jsonb_build_object('source','development-seed','synthetic',true,'exampleNumber',i),
                '192.0.2.200','Synthetic development fixture/1.0',CASE WHEN i%9=0 THEN 'FAILURE' ELSE 'SUCCESS' END,
                CASE WHEN i%9=0 THEN 'Synthetic example: operation rejected (not a real request)' ELSE NULL END,
                now()-i*interval '37 minutes' FROM users u WHERE u.id=actor_id
            ON CONFLICT (id) DO NOTHING;
        END LOOP;
    END LOOP;
END;
$seed$;

COMMIT;
