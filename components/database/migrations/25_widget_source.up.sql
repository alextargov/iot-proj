-- Keep editable source independently of an Application CR or cluster availability.
BEGIN;
SET LOCAL lock_timeout = '5s';
ALTER TABLE widgets
    ADD COLUMN code text NOT NULL DEFAULT '' CHECK (octet_length(code) <= 1048576),
    ADD COLUMN workspace text NOT NULL DEFAULT '' CHECK (octet_length(workspace) <= 1048576);
COMMIT;
