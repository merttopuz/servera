# GitLab, Gitea and Forgejo

Besides GitHub ([its own guide](github.md)), Servera connects to **GitLab** (gitlab.com or your own)
and to **Gitea** or **Forgejo** (your own server, or Codeberg) with an access token. A connected
server's repositories work like GitHub's: listed in the repository picker, private ones built, every
push deployed, and each deployment's result shown beside the commit.
Why it works this way: [ADR 0044](../adr/0044-gitlab-gitea-forgejo.md).

A public repository from any host builds without a connection: paste its address.

## Connect a server

Settings → Git → **Add Git Server**:

1. **GitLab** or **Gitea or Forgejo**. Servera tells Forgejo apart by itself.
2. **Address**: `https://gitlab.com`, or your server's, such as `https://git.example.com`. A server
   under a path (`https://example.com/git`) works too.
3. **Access token**, made on the server (the dialog links to the page):

   | Server | Token | Scopes |
   |---|---|---|
   | GitLab | a personal, group or project access token | `api`, `read_repository` |
   | Gitea, Forgejo | Settings → Applications → Generate New Token | repository: read and write, user: read |

   The token is checked when you connect, then stored encrypted. Servera reads with it the
   repositories its account reaches.
4. With more than one workspace, tick the workspaces that may use it (all by default). Change it
   later in the **Workspaces** table under the servers; see [Workspaces](workspaces.md#github).

Remove a server with **Remove** beside it: Servera deletes the webhooks it made there. What runs
keeps running; services building its private repositories cannot build again until a connection
reaches them.

## What the token is used for

| Use | GitLab | Gitea, Forgejo |
|---|---|---|
| Listing repositories and branches | `GET /projects?membership=true`, `/repository/branches` | `GET /user/repos`, `/branches` |
| Cloning for a build (the token goes to that clone only) | user `oauth2` | user: the token's owner |
| Deploying on push | a project webhook, `X-Gitlab-Token` | a repository webhook, signed with HMAC-SHA256 |
| Commit statuses (`servera/<service> (<environment>)`) | `POST /statuses/:sha` | `POST /statuses/:sha` |
| Changed files, for watch paths | the webhook; `GET /repository/compare` when checking | the webhook |
| Previews | `GET /merge_requests`, merge request notes | `GET /pulls`, issue comments |
| Wait for CI | `GET /repository/commits/:sha/statuses` | `GET /commits/:sha/status` |

Tokens are never written to disk or logs, and Servera removes them from any error it shows.

## Deploying on push

Servera adds a webhook to each repository a service builds, on its own: when a service is created
or its source changes, when a workspace is given the server, and every ten minutes. It points at
`https://<dashboard>/api/v1/git/<connection>/push` and carries a secret of its own per repository.
Webhooks need:

- **The server to reach the dashboard**: the dashboard on a public domain, or the Git server on the
  same private network as the installation.
- **The token to have write access** (repository hooks need it). Without it Servera says so beside
  the server in Settings → Git, and finds new commits by checking every 30 seconds instead.
- **Gitea and Forgejo** refuse webhooks to private addresses unless allowed. When both run on one
  network, add the dashboard's host to `[webhook] ALLOWED_HOST_LIST` in the server's `app.ini`
  (for example `ALLOWED_HOST_LIST = private` or the host name).

Checking every 30 seconds keeps running beside webhooks, as a safety net for a missed delivery.
A push that deletes a branch deploys nothing. **Watch paths** work as with GitHub: the webhook lists the changed
files; a GitLab push of more than 20 commits, whose files it does not list, deploys.

## A server on your own network

A Git server reachable only on your network can use plain `http://` when its address is private: a
private or loopback IP, `localhost`, a single-label name, or a name ending in `.lan`, `.local`,
`.home.arpa` or `.internal`. Servera marks such a server **HTTP on your network** and sends its
token there unencrypted, so use it on a network you trust. Plain HTTP to a public address is
refused; use HTTPS.

Builds run on every server of the installation, so each must reach the Git server by the address
you give: use an address or name all of them resolve.

Only an administrator adds a connection, and only through a connection does Servera call a private
address: a repository address a member types is fetched through the same guard as any other
outside request, and never reaches the installation's own network.

## Previews

[Pull request previews](previews.md) work as on GitHub: each open merge request (GitLab) or pull
request (Gitea, Forgejo) aimed at the branch a service builds gets an environment running its
branch, deleted when it is closed or merged, and Servera keeps one note or comment on it with the
preview's links. A change request from a fork gets none. The token needs to write comments (`api`
on GitLab, repository write on Gitea and Forgejo); without it the commit statuses carry the links
([ADR 0045](../adr/0045-previews-and-ci-on-every-git-host.md)).

## Wait for CI

Settings → Source → Branch → **Wait for CI** makes a push wait for the commit's CI before it deploys,
as on GitHub ([how it decides](github.md#wait-for-ci)). Servera reads the commit's statuses:

- **GitLab:** every pipeline job and every status another CI posted. A job allowed to fail does not
  fail it; a manual or skipped job does not hold it.
- **Gitea, Forgejo:** every commit status, from Actions or another CI. A warning passes.

A pipeline finishing (GitLab) or a status changing (Gitea) wakes Servera at once through the
webhook; otherwise, and always on Forgejo, which has no status event, Servera looks every 20
seconds.

## Upgrade note

Builds of a connected server's private repositories need the agent of this release on every server:
after upgrading the dashboard, run **Upgrade Servers** (Settings → Updates) on an installation with
more than one.
