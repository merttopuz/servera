-- Git connections beyond GitHub: GitLab, Gitea and Forgejo (ADR 0044).

-- +goose Up
CREATE TABLE git_connections (
    id         uuid PRIMARY KEY,
    kind       text        NOT NULL CHECK (kind IN ('gitlab', 'gitea')),
    flavor     text        NOT NULL DEFAULT '', -- 'forgejo' for a Forgejo, which speaks Gitea's API
    name       text        NOT NULL,
    base_url   text        NOT NULL,           -- https://gitlab.com, https://git.example.com, http://gitea.lan:3000
    account    text        NOT NULL,           -- whose token it is (the login the provider reports)
    token_enc  bytea       NOT NULL,           -- sealed access token
    created_at timestamptz NOT NULL DEFAULT now()
);

-- The webhooks Servera made on a connection's repositories, to remove them when nothing follows a
-- repository any more.
CREATE TABLE git_hooks (
    connection_id uuid        NOT NULL REFERENCES git_connections (id) ON DELETE CASCADE,
    repo          text        NOT NULL,        -- owner/name (Gitea) or group/sub/project (GitLab)
    hook_id       text        NOT NULL,
    secret_enc    bytea       NOT NULL,        -- sealed secret the hook signs or sends
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (connection_id, repo)
);

-- A workspace is given a connection in github_access as 'gitlab:<id>' or 'gitea:<id>', beside the
-- GitHub logins, '@token' and '*' it holds already (a GitHub login has no colon). The table keeps
-- its name and rows, so the release before this one runs on this schema too (ADR 0021).

-- +goose Down
DELETE FROM github_access WHERE account LIKE 'gitlab:%' OR account LIKE 'gitea:%';
DROP TABLE git_hooks;
DROP TABLE git_connections;
