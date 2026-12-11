# Workspaces

A workspace holds projects. An installation starts with one, **Personal**, and someone who works
alone never needs another: nothing asks for one. Make more to keep things apart (work, side
projects, experiments), or, once members and invitations come, one per team or client
([ADR 0042](../adr/0042-workspaces.md)).

## Switching, making, renaming

The workspace's name in the bar is a menu:

- the workspaces you are in, each with its number of projects; pick one to switch to it;
- **New Workspace…** makes one, which you own, and switches to it;
- **Settings** (its owner or an admin): its name and its logo;
- **Delete**, offered for an empty workspace you own; your last workspace stays.

A workspace can have a **logo**, shown next to its name in the bar and the menu; without one, the
name stands alone. Any image the browser can open works: it is cropped to its centre and kept as a
256×256 PNG. The API takes a square PNG or JPEG of at most 256 KiB (`PUT
/api/v1/workspaces/{id}/logo`), never SVG, which can carry script.

The dashboard remembers the workspace you chose, per browser. The projects page lists its projects,
and a new project, a Compose import or an import from Railway goes into it. Opening a project, from
search or a link, switches to the project's workspace. Search (⌘K) and the status in the bar cover
every workspace.

## Moving a project

Project → Settings → General → **Workspace**, shown once you have another workspace you own or
administer. Nothing the project runs changes: its services, domains, volumes, deployments and its
address in the dashboard stay as they are. Only who can see and change it does. Its audit history
stays with the workspace it happened in.

## What stays shared

Servers, and the installation's settings (updates, backup destinations, GitHub, Cloudflare,
notifications), belong to the installation, not to a workspace. They are managed by the
installation's **administrator**: the person who set Servera up. Owning a workspace does not make
anyone the administrator.

Project slugs are unique across the installation, as generated domains are made of them: a second
project called `api`, in any workspace, gets the slug `api-2`.

## From the CLI and agents

`servera up --new --workspace "Side projects"` creates a project in a workspace, links the directory
and deploys it, and the MCP server's `list-workspaces` tool lists yours. The API: `POST /api/v1/workspaces`,
`PATCH /api/v1/workspaces/{id}`, `DELETE /api/v1/workspaces/{id}` and
`POST /api/v1/projects/{id}/move` with `{"workspaceId": "…"}`.
