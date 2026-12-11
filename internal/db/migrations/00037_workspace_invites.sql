-- Invitations to a workspace (ADR 0043).

-- +goose Up
CREATE TABLE workspace_invites (
    id           uuid PRIMARY KEY,
    workspace_id uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    email        text        NOT NULL,
    role         text        NOT NULL CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
    token_hash   bytea       NOT NULL UNIQUE, -- sha256 of the secret in the link
    invited_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    accepted_at  timestamptz,
    accepted_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    revoked_at   timestamptz
);
CREATE INDEX workspace_invites_workspace_idx ON workspace_invites (workspace_id) WHERE accepted_at IS NULL AND revoked_at IS NULL;

-- +goose Down
DROP TABLE workspace_invites;
