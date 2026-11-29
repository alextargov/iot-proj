BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE device_simulators (
    id uuid PRIMARY KEY CHECK (id <> '00000000-0000-0000-0000-000000000000'),
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    name varchar(128) NOT NULL,
    metric_name varchar(128) NOT NULL,
    unit varchar(32),
    pattern text NOT NULL CHECK (pattern IN ('CONSTANT','RANDOM','SINE','STEP')),
    min_value double precision NOT NULL CHECK (min_value BETWEEN -1e12 AND 1e12),
    max_value double precision NOT NULL CHECK (max_value BETWEEN -1e12 AND 1e12 AND max_value >= min_value),
    interval_seconds integer NOT NULL CHECK (interval_seconds BETWEEN 1 AND 3600),
    period_seconds integer NOT NULL CHECK (period_seconds BETWEEN 2 AND 86400),
    simulate_operations boolean NOT NULL DEFAULT true,
    state text NOT NULL DEFAULT 'STOPPED' CHECK (state IN ('RUNNING','PAUSED','STOPPED')),
    sample_count integer NOT NULL DEFAULT 0 CHECK (sample_count >= 0),
    last_run_at timestamptz,
    next_run_at timestamptz,
    last_error varchar(512),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX device_simulators_tenant ON device_simulators(tenant_id, device_id);
CREATE INDEX device_simulators_due ON device_simulators(next_run_at) WHERE state = 'RUNNING';

CREATE TABLE discovered_devices (
    id uuid PRIMARY KEY CHECK (id <> '00000000-0000-0000-0000-000000000000'),
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    fingerprint varchar(64) NOT NULL,
    name varchar(128) NOT NULL,
    protocol text NOT NULL CHECK (protocol = 'SSDP'),
    address varchar(64) NOT NULL,
    service_type varchar(256) NOT NULL,
    location varchar(1024),
    server varchar(256),
    last_seen_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    UNIQUE (tenant_id, fingerprint)
);
CREATE INDEX discovered_devices_tenant_expiry ON discovered_devices(tenant_id, expires_at);

COMMIT;
