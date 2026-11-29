BEGIN;
SET LOCAL lock_timeout = '5s';
-- This explicitly drops group hierarchy/membership only, never device records.
DROP TABLE device_group_devices;
DROP TABLE device_groups;
ALTER TABLE devices DROP CONSTRAINT devices_tenant_id_id_unique;
COMMIT;
