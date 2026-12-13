# Architecture Decision Records

Every decision that is expensive to reverse gets a short record here: the context, the
decision, the alternatives and the consequences. Accepted records are not rewritten; a later
record supersedes an earlier one.

| # | Title | Status |
|---|---|---|
| [0001](0001-hosting-provider.md) | Hosting provider for the first production node | Accepted |
| [0002](0002-operating-system.md) | Host operating system | Accepted |
| [0003](0003-language-and-stack.md) | Language and stack | Accepted |
| [0004](0004-orchestration.md) | Orchestration: our own node agent on Docker Engine | Accepted |
| [0005](0005-edge-proxy.md) | Edge proxy and TLS: Caddy driven by the agent | Accepted |
| [0006](0006-builds.md) | Builds: BuildKit with Railpack or Dockerfile | Accepted |
| [0007](0007-data-durability.md) | Data durability | Accepted (staged rollout) |
| [0008](0008-control-plane-state.md) | Control-plane state in PostgreSQL | Accepted |
| [0009](0009-networking.md) | Private networking | Accepted (refined by 0011) |
| [0010](0010-license.md) | License: Apache-2.0 | Accepted |
| [0011](0011-multi-node.md) | Multi-node: WireGuard mesh, routed subnets, proxies | Accepted |
| [0012](0012-cli-and-mcp.md) | CLI and MCP server mirror Railway's | Accepted |
| [0013](0013-config-as-code.md) | Config as code: servera.json and railway.json | Accepted (amended by 0014) |
| [0014](0014-servera-ts.md) | servera.ts: typed configuration compiled to servera.json | Accepted |
| [0015](0015-releases-and-upgrades.md) | Release images and safe upgrades | Accepted |
| [0016](0016-build-isolation.md) | Build isolation | Accepted |
| [0017](0017-object-storage.md) | Object storage: S3-compatible buckets on Garage | Accepted |
| [0018](0018-deployment-variable-snapshots.md) | Deployments keep an encrypted copy of their variables | Accepted |
| [0019](0019-services-per-environment.md) | A service may exist in some environments only | Accepted |
| [0020](0020-central-log-store.md) | A central store for runtime logs | Accepted |
| [0021](0021-upgrade-compatibility.md) | Upgrade compatibility rules | Accepted |
| [0022](0022-one-click-upgrades.md) | One-click upgrades from the dashboard | Accepted (amended) |
| [0023](0023-cloudflare-dns.md) | Setting up custom domains through Cloudflare's API | Accepted |
| [0024](0024-brand-mark.md) | The brand mark | Accepted |
| [0025](0025-moving-from-railway.md) | Moving from Railway: a kept move, a guided cutover, Move Back | Accepted |
| [0026](0026-database-browser.md) | The database browser runs inside the database's container | Accepted |
| [0027](0027-database-images.md) | Servera's database images, declared extensions, stable collation and rebuilds | Accepted |
| [0028](0028-stable-service-addresses.md) | Every service has one stable private address | Accepted |
| [0029](0029-pinned-images-and-version-catalog.md) | Pinned images, image updates and the version catalog | Accepted |
| [0030](0030-stacks.md) | Stacks: ready-made projects of self-hosted apps | Accepted (amended by 0040) |
| [0031](0031-surviving-a-node-loss.md) | Surviving the loss of a node: image copies, spread replicas, automatic recovery | Accepted |
| [0032](0032-postgres-high-availability.md) | Highly available Postgres: a standby, and when failover may be automatic | Accepted |
| [0033](0033-automatic-takeover.md) | Automatic takeover of a Postgres database, decided by a majority | Accepted |
| [0034](0034-account-security.md) | Two-step sign-in, passwords, sessions and recovery | Accepted |
| [0035](0035-volume-backups.md) | Backups of app volumes | Accepted |
| [0036](0036-mysql-point-in-time-recovery.md) | Point-in-time recovery for MySQL and MariaDB | Accepted |
| [0037](0037-tls-for-tcp-proxies.md) | TLS for databases reached through a TCP proxy | Accepted |
| [0038](0038-docker-compose-import.md) | Importing a Docker Compose file | Accepted |
| [0039](0039-removing-deleted-volumes.md) | Removing the data of deleted volumes | Accepted |
| [0040](0040-templates-as-compose-files.md) | Templates are Compose files | Accepted |
| [0041](0041-pull-request-previews.md) | Pull request previews | Accepted |
| [0042](0042-workspaces.md) | Workspaces | Accepted |
| [0043](0043-workspace-members-and-invitations.md) | Workspace members and invitations | Accepted |
| [0044](0044-gitlab-gitea-forgejo.md) | GitLab, Gitea and Forgejo | Accepted |
| [0045](0045-previews-and-ci-on-every-git-host.md) | Previews and Wait for CI on every Git host | Accepted |
| [0046](0046-openapi-from-declared-routes.md) | The OpenAPI document, built from declared routes | Accepted |
| [0047](0047-wal-archive-size-and-pitr-setting.md) | The WAL archive's size, and point-in-time recovery as a setting | Accepted |
| [0048](0048-static-builder.md) | A static builder | Accepted |

## Template

```markdown
# NNNN. Title

- **Status:** Proposed | Accepted | Superseded by NNNN
- **Date:** YYYY-MM-DD

## Context
## Decision
## Alternatives considered
## Consequences
```
