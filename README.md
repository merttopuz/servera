# Servera

**An open-source, self-hosted platform for deploying apps, databases and domains with a
Railway-like experience, on servers you control.**

> **Status: public preview.** Servera runs real projects, but it is young: expect rough edges,
> read the [upgrade notes](CHANGELOG.md) before upgrading, and keep off-site backups on. Issues and
> pull requests are very welcome.

![A project in Servera: a storefront, an admin panel and a worker calling an API, backed by Postgres, Redis and a bucket](docs/images/project-canvas.png)

## Why

Usage-based PaaS pricing is great until it isn't. Most of a growing bill pays for memory held by
idle containers and for traffic, while the same workload fits on one dedicated server for a flat
monthly price. Servera keeps the experience (push to deploy, one-click databases, domains with
automatic TLS, variables, logs, a clean dashboard) and drops the per-minute meter.

## What you get

- **Apps from a repository, a directory or an image**: Railpack or Dockerfile builds, zero-downtime
  deploys, automatic rollback of a database deploy that does not start, cron services, TCP proxies.
- **Databases that are safe to depend on**: PostgreSQL 16–18 with about 95 extensions (pgvector,
  PostGIS, TimescaleDB, pg_cron…), MySQL and MariaDB LTS releases, Redis on Valkey with JSON, search
  and Bloom filters (or Redis itself, with time series and vector sets), MongoDB. Daily backups with off-site copies, weekly restore drills,
  point-in-time recovery for Postgres, verified rebuilds and upgrades, and a check that refuses an
  image that cannot open your data.
- **Private networking that does not break clients**: every service keeps one stable private name
  and address across deploys, restarts and moves, checked with long-running clients in Node, Bun,
  Python, Go and Java ([ADR 0028](docs/adr/0028-stable-service-addresses.md)).
- **Start in one step**: a repository, a database, a Docker image or a template (n8n, Uptime Kuma,
  Umami, Metabase, Gitea, Ghost, WordPress, Directus, Vaultwarden, NocoDB, GlitchTip) from one
  palette, with its database wired by references.
- **Domains with automatic TLS**, optionally set up through Cloudflare's API.
- **A preview per pull request**: each open pull request runs its branch in an environment of its
  own, with empty databases and its own domains, linked on the pull request and deleted when it
  closes ([guide](docs/guides/previews.md)).
- **Bring a Docker Compose file**: its services become Servera services and its databases managed
  ones, previewed on a canvas before anything is created ([guide](docs/guides/compose.md)).
- **Move from Railway**: import a project with its services, variables and domains, and copy its
  Postgres, MySQL, MariaDB, Redis and MongoDB data.
- **Several servers**: add nodes over an encrypted mesh; services find each other by name wherever
  they run, replicas spread across servers, and when a server is lost its stateless services run
  again on the others, from a copy of their image.
- **Made for AI agents**: a CLI and an MCP server whose tools are named like Railway's, so Claude
  Code, Cursor, Codex and others deploy and operate projects for you. Config as code in `servera.ts`.

![Starting a new project: a repository, a database, a template, a Docker image, a bucket or an import from Railway](docs/images/new-project.png)

## Quick start

**On a server** (Ubuntu 24.04 or 26.04): follow [Installation](docs/guides/installation.md), or
[a production server on Hetzner](docs/guides/hetzner.md).

**With your AI agent**: open your installation's **Agents** page and paste the prompt into your
agent; it installs the CLI, asks you to approve its sign-in and deploys your project
([AI agents](docs/guides/agents.md)). By hand:

```bash
curl -fsSL https://servera.example.com/cli/install.sh | sh
servera login https://servera.example.com
servera mcp install          # or: servera up
```

**On your machine, to work on Servera**: `make dev` (needs Docker, Go and Node.js), then open
http://servera.localhost ([local development](docs/guides/local-development.md)).

## Documentation

- Start here: [Installation](docs/guides/installation.md) · [AI agents](docs/guides/agents.md) ·
  [Import from Railway](docs/guides/import-from-railway.md) · [Upgrading](docs/guides/upgrading.md)
- Deploying: [Starting a project](docs/guides/new-project.md) · [Builds](docs/guides/builds.md) · [Images and updates](docs/guides/images.md) · [Variables](docs/guides/variables.md) · [Languages](docs/guides/languages.md) ·
  [Domains](docs/guides/domains.md) · [TCP proxies](docs/guides/tcp-proxy.md) ·
  [Config as code](docs/guides/config-as-code.md) · [GitHub](docs/guides/github.md) · [GitLab, Gitea and Forgejo](docs/guides/git-servers.md) · [Pull request previews](docs/guides/previews.md)
- Data: [Databases](docs/guides/databases.md) · [High availability](docs/guides/high-availability.md) · [Backups and point-in-time recovery](docs/guides/backups.md) ·
  [Disaster recovery](docs/guides/disaster-recovery.md) · [Database passwords](docs/guides/database-passwords.md) ·
  [Buckets](docs/guides/buckets.md) · [Disks and RAID](docs/guides/disks.md)
- Operating: [Logs](docs/guides/logs.md) · [HTTP logs](docs/guides/http-logs.md) ·
  [Observability](docs/guides/observability.md) · [Alerts](docs/guides/alerts.md) ·
  [Several servers](docs/guides/multi-node.md)
- Tools: [CLI](docs/guides/cli.md) · [MCP server](docs/guides/mcp.md) · [API tokens](docs/guides/api-tokens.md) ·
  [Workspaces](docs/guides/workspaces.md)
- Design: [Architecture](docs/architecture/overview.md) · [Security model](docs/architecture/security.md) ·
  [Decision records](docs/adr/README.md) · [Roadmap](docs/ROADMAP.md) · [Experience design](docs/design/experience.md)
- Research: [Railway feature map](docs/research/railway-feature-map.md) ·
  [CLI and MCP parity](docs/research/railway-cli-mcp-parity.md) ·
  [Competitive landscape](docs/research/competitive-landscape.md)

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md): how to run the stack and the tests, and the conventions
(docs and an ADR with the change, the client matrix for anything that touches how services run).
Report vulnerabilities privately as described in [SECURITY.md](SECURITY.md). Everyone follows the
[code of conduct](CODE_OF_CONDUCT.md).

## License

[Apache License 2.0](LICENSE) ([ADR 0010](docs/adr/0010-license.md)).
