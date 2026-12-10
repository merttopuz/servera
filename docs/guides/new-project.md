# Starting a project

**New** (on the Projects page, or `/new`) opens one palette over the Servera mark. Pick what the
project starts with; Servera creates the project, deploys it and opens it on that service.

| Choice | What it does |
| --- | --- |
| **GitHub Repository** | Your repositories (through the GitHub App, newest push first), searchable; or paste any public repository's URL. Deploys the default branch and redeploys on every push. |
| **Database** | PostgreSQL, MySQL, MariaDB, Redis (Valkey) or MongoDB, the newest supported version; search for an earlier one (`8.4`, `16`). |
| **Template** | A self-hosted app with the database it needs, wired together and given a domain (below). |
| **Docker Image** | Any public image (`nginx:alpine`, `ghcr.io/owner/app:latest`); pinned by digest when it deploys ([images](images.md)). |
| **Bucket** | S3-compatible object storage. |
| **Import from Railway** | A Railway project, with its services, variables and data ([guide](import-from-railway.md)). |
| **Empty Project** | Nothing yet; add services from its canvas. |

Typing in the palette narrows the choices. Paste a GitHub URL or `owner/name` and it is offered to
deploy right away; paste an image reference and the same. Describe what you want to build in words,
and the palette offers a prompt for your AI agent that builds and deploys it here
([Agents](agents.md)).

## Templates

| Template | Services | Licence |
| --- | --- | --- |
| n8n | n8n, Postgres | Sustainable Use License |
| Uptime Kuma | Uptime Kuma (with a volume) | MIT |
| Umami | Umami, Postgres | MIT |
| Metabase | Metabase, Postgres | AGPL-3.0 |
| Gitea | Gitea (with a volume), Postgres | MIT |
| Ghost | Ghost (with a volume), MySQL 8.4 | MIT |
| Directus | Directus (with a volume), Postgres | BSL-1.1 |
| GlitchTip | GlitchTip (with a volume), Postgres, Redis | MIT |

Each app gets a generated domain, its database's connection through references
(`${{Postgres.PGHOST}}`…) and new secrets of its own. Directus's first admin is
`admin@example.com` with the generated `ADMIN_PASSWORD` (its Variables tab). GlitchTip's first
account is the one you sign up with; sign-up closes after it (`ENABLE_USER_REGISTRATION`), and
its emails go to its log until you set `EMAIL_URL` to an SMTP server. Its Postgres starts with
`-c max_locks_per_transaction=512`, which GlitchTip's migrations need; the option stays in the
database's start command (Settings → Deploy), where it can be changed. The same templates are
in a project's **Add** palette. They are ordinary services afterwards: change anything.
[ADR 0030](../adr/0030-stacks.md) says how a template is added.
