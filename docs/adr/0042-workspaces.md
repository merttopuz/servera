# 0042. Workspaces

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

Every project belongs to a workspace, and the schema has had workspaces and their members (owner,
admin, member, viewer) since the first migration. Nothing manages them: setup creates one workspace
named Personal, the dashboard shows the first workspace's name, and there is no way to rename it,
make another or move a project between them. People want to keep work, hobby and throwaway projects
apart, and an installation shared by a team or an agency needs one workspace per team or client,
each with its own people.

One rule stands in the way. The installation's administrator is "the owner of any workspace": with
one workspace and one user that was the same person. Once anyone can create a workspace, and so own
one, that rule would hand servers, backups, updates and every installation setting to them.

## Decision

1. **The installation's administrator is a property of the user.** `users.admin`, set for the user
   created at setup. The migration sets it for every owner of a workspace, which is who
   administered the installation until now, so nothing changes for anyone. Servers, installation
   settings (updates, backups' destinations, the GitHub App, Cloudflare, notifications channels,
   feature flags) and upgrades are the administrator's; owning a workspace administers that
   workspace only.
2. **Workspaces group projects and decide who sees them.** The installation's administrator
   creates workspaces (amended below) and owns them; ownership can then be handed to others. Its owner or an admin can rename it. Its owner can delete it once it
   has no projects; a user's last workspace cannot be deleted.
3. **Servers stay shared.** A workspace does not get its own servers: placement, capacity and the
   mesh are the installation's. Dedicating servers to a workspace can come later on top of this.
4. **A project can move to another workspace,** by someone who is an owner or admin of both.
   Nothing it runs changes: services, domains, volumes, deployments and its URL stay as they are;
   only who can see and change it does. Its audit history stays with the workspace it happened in.
5. **Project slugs are unique across the installation,** no longer per workspace: generated domains
   are made of a service's and a project's slug, so two workspaces with a project called `api`
   would otherwise ask for the same hostname. Existing installations have one workspace, so no slug
   changes.
6. **The dashboard follows one workspace at a time.** The workspace name in the bar is a switcher
   (switch, create, and a way to the workspace's group in Settings: name, logo, deleting it), with the workspace's logo when it has one: a square PNG or JPEG kept
   in the database (at most 256 KiB), never SVG, and nothing in its place without one. The chosen workspace is remembered per browser; the projects page lists
   its projects, and new projects, Compose and Railway imports go to it. Opening a project switches
   to the project's workspace. The CLI already takes `--workspace` and the MCP server lists
   workspaces.

Not in this decision: inviting people to a workspace and changing their roles (the next step, which
single sign-on builds on), limits per workspace, and servers per workspace.

## Alternatives considered

- **Folders or tags on projects.** They would group projects, but they decide nothing about who sees
  what, and a team installation needs exactly that. Workspaces already exist in the schema and in
  every permission check.
- **Keep the administrator as the owner of the first workspace.** It depends on creation order and
  breaks the day the first workspace is deleted or handed over; a flag on the user says what it
  means.
- **Slugs unique per workspace, with a suffix on the generated domain when one is taken.** Generated
  domains would then depend on what other workspaces hold, and a move could collide; one namespace
  is simpler and is what people see in the domains anyway.

## Consequences

- A migration adds `users.admin`. Every check of "installation administrator" reads it instead of
  workspace ownership.
- New API: create, rename and delete a workspace; move a project. `GET /me` says whether the user is
  the administrator.
- Project names can repeat across workspaces; their slugs get a number when one is taken anywhere
  (`api-2`), as within a workspace before.
- Members and invitations come next, on the same tables.

## Amendment: isolation between workspaces (2026-12-11)

An audit of every API route for an installation with several workspaces and people found what one
user had never exposed. Decided and done:

- **Only the administrator creates workspaces.** A workspace runs containers on the installation's
  servers; letting anyone invited as a viewer make one would hand every invitee compute and the
  footholds below. The administrator makes a workspace and gives it to people as its owners.
- **GitHub accounts are given to workspaces.** The GitHub App's installations and
  `SERVERA_GITHUB_TOKEN` are the installation's; each workspace may use the accounts the
  administrator gave it (`github_access`; Settings → GitHub → Workspaces, or ticked when a
  workspace is created). Builds, auto-deploys, previews, commit statuses, CI checks and the repository
  pickers all use only those. An upgrade gives every existing workspace every account, as before.
- **A service never runs another service's build.** Images Servera built (`servera/<service>:<deployment>`)
  exist only on the servers; an image source naming another service's is refused when saved and
  when deployed, whatever wrote the config.
- **Names under the installation's domain are generated.** A custom hostname under the base domain is
  the administrator's to choose; others get generated ones, so no one takes the name another
  workspace's service will be given. Proving ownership of a custom domain of one's own (a DNS TXT
  record) is still to come; until then a custom domain is first come, first served.
- **Servers are the administrator's to see.** Others get a server's name and state, not its address,
  capacity, versions, load or metrics, and cannot place a service on a server taken out of
  placement.
- **A database's shell, image and start command are an admin's**, as its browser's writes and version
  already were.
- **Events and invitations.** The live changes stream sends a workspace's events to its members
  only, rechecks membership every few seconds, and gives project-scoped tokens only their projects'
  events. Invitations are limited to 30 an hour per person.
