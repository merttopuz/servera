-- Workspaces people manage, and an installation administrator apart from them (ADR 0042).

-- +goose Up
-- The installation's administrator is a property of the user, not of owning a workspace.
ALTER TABLE users ADD COLUMN admin boolean NOT NULL DEFAULT false;
-- Whoever administered the installation until now: the owners of a workspace.
UPDATE users SET admin = true WHERE id IN (SELECT user_id FROM workspace_members WHERE role = 'owner');

-- A deleted workspace keeps its row, as a deleted project does, for the projects deleted in it.
ALTER TABLE workspaces ADD COLUMN deleted_at timestamptz;

-- An optional square logo (PNG or JPEG, at most 256 KiB); its time versions its address.
ALTER TABLE workspaces ADD COLUMN logo bytea, ADD COLUMN logo_type text, ADD COLUMN logo_updated_at timestamptz;

-- +goose Down
ALTER TABLE workspaces DROP COLUMN logo, DROP COLUMN logo_type, DROP COLUMN logo_updated_at;
ALTER TABLE workspaces DROP COLUMN deleted_at;
ALTER TABLE users DROP COLUMN admin;
