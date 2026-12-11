# Workspaces

A workspace holds projects and the people who work on them. An installation starts with one,
**Personal**, and someone who works alone never needs another or anyone in it: nothing asks. Make
more to keep things apart (work, side projects, experiments), and invite people to a workspace to
work on it together, one per team or client ([ADR 0042](../adr/0042-workspaces.md),
[ADR 0043](../adr/0043-workspace-members-and-invitations.md)).

## Switching, making, renaming

The workspace's name in the bar is a menu:

- the workspaces you are in, each with its number of projects; pick one to switch to it;
- **New Workspace** (the installation's administrator) makes one, which you own, and switches to
  it; tick the GitHub accounts its members may deploy from;
- **Workspace Settings** opens Settings → the workspace's own group: **General** (its logo, its name,
  and deleting it, for an empty workspace you own; your last workspace stays) for owners and admins,
  and **Members** for everyone in it.

A workspace can have a **logo**, shown next to its name in the bar and the menu; without one, the
name stands alone. Any image the browser can open works: it is cropped to its centre and kept as a
256×256 PNG. The API takes a square PNG or JPEG of at most 256 KiB (`PUT
/api/v1/workspaces/{id}/logo`), never SVG, which can carry script.

The dashboard remembers the workspace you chose, per browser. The projects page lists its projects,
and a new project, a Compose import or an import from Railway goes into it. Opening a project, from
search or a link, switches to the project's workspace. Search (⌘K) and the status in the bar cover
every workspace.

## Members and invitations

Settings → **Members** lists who is in the current workspace and with which role:

| Role | Can |
| --- | --- |
| Viewer | See projects, deployments, logs and metrics; not variables, which hold secrets. |
| Member | Also read and change variables, deploy, and add services and domains. |
| Admin | Also invite people, change roles (not owners'), change project settings and add environments. |
| Owner | Everything: owners, deleting projects, and deleting the workspace. |

To invite someone, an owner or admin enters their email address and a role. The invitation is a
link, shown to copy and send however you like; when SMTP is set up (Settings → Notifications),
Servera emails it too. It works for 7 days, once, and only for that address:

- with no account for the address, the link asks for a name and a password, and the new account
  (which does not administer the installation) is signed in, already in the workspace;
- with one, it asks to sign in, and the workspace is added to that account.

Pending invitations are listed with the members and can be revoked. Owners and admins change roles
and remove people; only an owner makes or unmakes an owner, and a workspace always keeps one.
Anyone else can leave a workspace from the same list. There is no open sign-up: an account comes
from setup or an invitation.

Everyone has their own **Settings → Account** (password, two-step sign-in, sessions) and
**API Tokens**, which reach the workspaces they are in, with their role there.

## Moving a project

Project → Settings → General → **Workspace**, shown once you have another workspace you own or
administer. Nothing the project runs changes: its services, domains, volumes, deployments and its
address in the dashboard stay as they are. Only who can see and change it does. Its audit history
stays with the workspace it happened in.

## GitHub

The GitHub App, `SERVERA_GITHUB_TOKEN` and the GitLab, Gitea and Forgejo servers connected in
Settings → Git ([guide](git-servers.md)) are the installation's. Each workspace uses the accounts
and servers the administrator gave it, in Settings → Git → **Workspaces** (one click per account and
workspace) or when creating it: its members list, build, preview and auto-deploy the private
repositories of those accounts, and no others. Public repositories work in every workspace.

## What stays shared

Servers, and the installation's settings (updates, backup destinations, GitHub, Cloudflare,
notifications), belong to the installation, not to a workspace. They are managed by the
installation's **administrator**: the person who set Servera up. Owning a workspace does not make
anyone the administrator.

Project slugs are unique across the installation, as generated domains are made of them: a second
project called `api`, in any workspace, gets the slug `api-2`. Names under the installation's own
domain are generated; only the administrator picks one by hand.

Only the administrator sees the Servers page. Everyone else sees a server's name and state where
they pick one (moving a service), and cannot move a service onto a server taken out of placement.

## From the CLI and agents

`servera up --new --workspace "Side projects"` creates a project in a workspace, links the directory
and deploys it, and the MCP server's `list-workspaces` tool lists yours. The API: `POST /api/v1/workspaces`,
`PATCH /api/v1/workspaces/{id}`, `DELETE /api/v1/workspaces/{id}`,
`POST /api/v1/projects/{id}/move` with `{"workspaceId": "…"}`, and for members
`GET /api/v1/workspaces/{id}/members`, `POST /api/v1/workspaces/{id}/invites` with
`{"email": "…", "role": "member"}` (its answer holds the link's secret, once),
`PATCH`/`DELETE /api/v1/workspaces/{id}/members/{userId}` and
`DELETE /api/v1/workspaces/{id}/invites/{inviteId}`.
