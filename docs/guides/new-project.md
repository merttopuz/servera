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
| **Docker Compose** | A `docker-compose.yml`, pasted, uploaded or fetched: its services, with managed databases, previewed on a canvas before anything is created ([guide](compose.md)). |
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
| WordPress | WordPress (with a volume), MySQL 8.4 | GPL-2.0 |
| Directus | Directus (with a volume), Postgres | BSL-1.1 |
| Vaultwarden | Vaultwarden (with a volume), Postgres | AGPL-3.0 |
| NocoDB | NocoDB (with a volume), Postgres | Sustainable Use License |
| GlitchTip | GlitchTip (with a volume), Postgres, Redis | MIT |

Each app gets a generated domain, its database's connection through references
(`${{postgres.POSTGRES_PASSWORD}}`…) and new secrets of its own. Directus's first admin is
`admin@example.com` with the generated `ADMIN_PASSWORD` (its Variables tab), and NocoDB's is
`admin@example.com` with the generated `NC_ADMIN_PASSWORD`. NocoDB still lets anyone else sign up,
as a viewer who sees only what they are invited to, until its super admin turns invite-only
sign-up on under Account → App Settings: do that right after signing in. GlitchTip's first
account is the one you sign up with; sign-up closes after it (`ENABLE_USER_REGISTRATION`), and
its emails go to its log until you set `EMAIL_URL` to an SMTP server. Its Postgres starts with
`-c max_locks_per_transaction=512`, which GlitchTip's migrations need; the option stays in the
database's start command (Settings → Deploy), where it can be changed. WordPress's installer
belongs to whoever opens the domain first, so finish it right after deploying. Its files live on
the volume, which the image fills only while it is empty: from then on WordPress, its themes and
its plugins update from its own dashboard, not through image updates.

Vaultwarden starts with sign-up closed, so nobody can make an account on it uninvited. Open
`/admin` on its domain with the generated `ADMIN_TOKEN` (its Variables tab), invite your address
under Users, then create the account at `/#/signup` with that address; without an SMTP server no
invitation email is sent, and the invitation is what lets the address sign up. Vaultwarden logs a
warning at every start that the token is in plain text, which is expected. To keep only a hash,
open a shell with `servera ssh -s Vaultwarden`, run `/vaultwarden hash`, put its output in
`ADMIN_TOKEN` and redeploy; `/admin` then asks for the password you typed.

The **Template** palette groups them by category (Analytics, Security…); the menu beside its search
shows one category, and the search covers names, categories and descriptions. The same templates are
in a project's **Add** palette (a few until you type, then all of them), `servera add -t <key>`
(`servera add -t list` lists them) and the `deploy-template` MCP tool. They are ordinary services
afterwards: change anything.

Each template is a Compose file in [`templates/`](../../templates/README.md), created exactly as
importing that file would be ([ADR 0040](../adr/0040-templates-as-compose-files.md)); the README
there says how to add one.
