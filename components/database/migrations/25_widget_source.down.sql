-- Destructive rollback: database-only widget source/workspaces are lost. Export
-- them before rolling back; Application CRs are not a complete source backup.
ALTER TABLE widgets DROP COLUMN workspace, DROP COLUMN code;
