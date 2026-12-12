# Pull request previews

A project can give each open pull request an environment of its own: the pull request's branch
runs there with its own domains, its link appears on the pull request, and the environment is
deleted when the pull request is closed or merged
([ADR 0041](../adr/0041-pull-request-previews.md)). It works the same on GitHub and on a connected
GitLab (merge requests), Gitea or Forgejo ([Git servers](git-servers.md),
[ADR 0045](../adr/0045-previews-and-ci-on-every-git-host.md)).

## Turning them on

Project → Settings → **Previews** → **Preview every pull request**.

Previews need the repository's Git server connected (Settings → Git: the GitHub App or
`SERVERA_GITHUB_TOKEN`, or a GitLab, Gitea or Forgejo connection given to the project's workspace)
and a service in the base environment built from one of its repositories. Until both are there the
page lists them as steps, each with what to do: connect a Git server, or connect one of the
project's apps to its repository; the switch waits for them. A repository on a server no connection
reads is named in a warning. When the GitHub App is not installed on a repository's account, the page
says so with a link to install it.

- **Copy from**: the environment a preview copies, production unless you choose another. A
  preview gets its services' settings and variables, never its data.
- **At most**: how many previews run at once (5 by default, up to 20). Each runs every service of
  the project; a pull request over the limit waits and gets a preview when another closes.

The list below shows every open pull request the project sees and what became of it: **Preview**
(with **Open** to switch to its environment), **Waiting for a Slot**, **From a Fork** or
**Dismissed**. **Check Now** looks at the Git servers at once.

## Which pull requests

A pull request gets a preview when it is open (drafts too), on a repository a service of the base
environment builds, and aimed at the branch that service follows (`main` for a service that
follows `main`).

**Pull requests from forks get none.** A preview runs the pull request's code with a copy of the
base environment's variables, and anyone can open a pull request from a fork. The same is true of
the branches of the repository itself: anyone who can push one runs code with those variables
before review. If the base environment holds secrets your repository's collaborators must not
reach, copy from a staging environment instead, or keep previews off.

## What a preview is

An environment named `pr-<number>` (the dashboard shows the pull request's title and number, with
a link to it in the top bar), copied from the base environment:

- the services built from the pull request's repository follow its branch, and each push to it
  deploys, as with any branch;
- every other service (databases, images, services of other repositories) runs as in the base
  environment;
- **databases start empty, with new passwords.** Run migrations and seed data as a pre-deploy
  command (Settings → Deploy), which the preview runs before it starts;
- a service with a domain in the base environment gets a generated one,
  `<service>-<project>-pr-42.<apps domain>`; custom domains are not copied;
- cron services run too, against the preview's own databases.

When the pull request is closed or merged, its preview is deleted with its data (no final backup;
the volumes' data is removed a day later). Deleting a preview's environment by hand keeps that pull
request from getting another until it is reopened. Turning previews off deletes the open ones.

## On the pull request

Every deployment reports a commit status, `servera/<service> (pr-42)`, on the pull request's
commit; a preview's **Details** link opens the service's preview domain.

With the GitHub App's **Pull requests: write** permission, Servera also keeps one comment on the
pull request listing each service with its link and status, updated as they deploy. Apps created
before previews ask for **Pull requests: read** only: add the permission on GitHub (the app's
settings → Permissions & events → Pull requests: Read and write) and accept it on the
installation. Without it, the commit statuses carry the links. The comment and the statuses need an
installation GitHub can reach (`https://`), since their links must open.

On GitLab the comment is a note on the merge request, on Gitea and Forgejo a comment on the pull
request, written with the connection's token. It is written when the installation is reachable
from the internet, or when the Git server is on the same private network as the installation.

## How pull requests are found

- With the GitHub App on a public installation, GitHub tells Servera at once (the `pull_request`
  event), and Servera also looks every minute.
- An installation GitHub cannot reach (a laptop, a private network) looks every minute with the
  app's token or `SERVERA_GITHUB_TOKEN`.
- A public repository without either is looked at every five minutes: GitHub allows 60 anonymous
  requests an hour.
- On GitLab, Gitea and Forgejo, the webhook Servera adds to the repository also carries merge and
  pull request events, so a change is seen at once where the Git server can reach the
  installation; Servera looks every minute too.

## API

| Request | Does |
|---|---|
| `GET /api/v1/projects/{id}/previews` | the settings, the base environment, the repositories watched and every open pull request |
| `PUT /api/v1/projects/{id}/previews` | `{enabled, baseEnvironmentId, limit}` (project admin) |
| `POST /api/v1/projects/{id}/previews/sync` | look at the Git servers now |

Preview environments appear in `GET /projects/{id}` (and `servera environment list`) with their
pull request (`preview: {repo, number, title, url, headRef}`).

## Testing locally

```bash
scripts/previews-test.sh   # previews against a fake GitHub API and a public repository
```
