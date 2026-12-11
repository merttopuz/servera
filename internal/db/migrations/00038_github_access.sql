-- Which GitHub accounts a workspace may use (ADR 0042, amended): the GitHub App and the static token
-- are the installation's, and their private repositories reach only the workspaces given them.

-- +goose Up
CREATE TABLE github_access (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    -- An account the App is installed on (lowercase login), '@token' for SERVERA_GITHUB_TOKEN, or
    -- '*' for every account and the token, now and later.
    account      text NOT NULL,
    PRIMARY KEY (workspace_id, account)
);
-- Until now every workspace used every account: they keep doing so until the administrator says
-- otherwise.
INSERT INTO github_access (workspace_id, account) SELECT id, '*' FROM workspaces WHERE deleted_at IS NULL;

-- +goose Down
DROP TABLE github_access;
