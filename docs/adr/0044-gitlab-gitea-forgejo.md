# 0044. GitLab, Gitea and Forgejo

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

Any public Git repository over HTTPS already builds: a service takes a clone URL, and polling reads
its branch over Git's smart HTTP. Everything else that makes a repository feel connected is GitHub's
alone, through a GitHub App the installation owns ([GitHub guide](../guides/github.md)): private
repositories, the repository and branch pickers, deploying on push through a webhook, commit
statuses, waiting for CI, the files a push changed (watch paths), and pull request previews (ADR
0041). People who self-host often keep their code on a GitLab (gitlab.com or their own) or a Gitea
or Forgejo of their own; for them Servera stops at public repositories.

GitLab and Gitea (Forgejo is a fork of Gitea with the same API) have no equivalent of a GitHub App
an installation can own and install on accounts. What they all have is an access token: personal,
or scoped to a group or organization.

## Decision

1. **A Git connection is a provider, an address and a token.** Settings → Git (the GitHub pane
   becomes one of its kinds) adds connections:
   - **GitLab**: `https://gitlab.com` or a self-managed address; a personal, group or project
     access token with `api` and `read_repository` (and `write_repository` is not needed).
   - **Gitea / Forgejo**: the instance's address; an access token with repository read and write
     (write is what creates webhooks and posts commit statuses) and user read.
   Several connections may exist, of the same kind too (two GitLab groups, a gitlab.com account and
   a company GitLab). The token is sealed like every secret ([ADR 0008](0008-control-plane-state.md))
   and checked when saved: the connection records whose token it is and what it reaches.
2. **Connections are given to workspaces**, as GitHub accounts are (ADR 0042): `github_access`
   holds them as `gitlab:<connection>` and `gitea:<connection>` beside the GitHub logins, `@token`
   and `*` (every account and connection). The table keeps its name and rows, so the release before
   runs on the new schema.
3. **A repository belongs to the connection on its host** that can read it: the service's clone
   URL's host picks the connections of that address, the first given to the project's workspace
   that reaches the repository lends its token. Nothing about a service's configuration changes:
   it still names a repository by its clone URL.
4. **What each connection does, as GitHub does:**
   - private builds: the token goes to the build as GitHub's does, scoped to the repository's
     owner on its host, with the username each provider expects (`x-access-token`, `oauth2`, the
     token's owner); an agent from before this decision sends GitHub's, which GitLab also accepts;
   - the repository and branch pickers list the connection's repositories;
   - **deploying on push**: Servera creates the project webhook (GitLab) or repository webhook
     (Gitea/Forgejo) itself when a service starts following a branch and the Git server can reach
     the installation (it is reachable from the internet, or the connection is on a private network
     with it), with a secret per hook, and removes it when nothing follows the repository any more.
     Otherwise the branch is polled every minute, as for GitHub;
   - **commit statuses**: building, deployed or failed, linked to the deployment;
   - **watch paths**: the files a push changed, from the push event or the compare API.
5. **Plain HTTP only on a private network.** A Gitea or Forgejo at home or in an office often
   answers on `http://gitea.lan:3000`. A connection may use `http://` only when its host is a
   private address (loopback, RFC 1918, link-local, unique local) or a name under `.lan`, `.local`,
   `.home.arpa` or `.internal`; there the token and the clone travel unencrypted on that network,
   and the dashboard says so. Every other address is HTTPS, and builds keep refusing any other
   protocol. A plain-HTTP repository builds only through such a connection given to the service's
   workspace: an `http://` address a member types without one is refused before any clone, so
   the build never becomes a way into the installation's own network.
6. **Not in this step:** merge/pull request previews and waiting for CI on GitLab and Gitea (they
   need the providers' pipeline and comment APIs; [ADR 0045](0045-previews-and-ci-on-every-git-host.md)
   adds them), OAuth sign-in instead of tokens, and Bitbucket.

## Alternatives considered

- **OAuth applications** (GitLab and Gitea both have them). They give per-user consent and token
  refresh, but need an app registered on every instance, a public callback and refresh handling;
  an access token is what self-hosters already make for CI, and OAuth can come later beside it.
- **Only webhooks configured by hand.** It needs no write access, but every repository then needs a
  manual step that Servera can do itself; a read-only token still works, with polling.
- **A generic "Git over HTTPS with a password" connection.** It covers builds but none of webhooks,
  statuses or pickers, which are what connecting a provider is for.

## Consequences

- A migration adds `git_connections` and `git_hooks`; `github_access` is unchanged in shape.
- The GitHub code moves behind a provider interface (repositories, branches, head, compare, status,
  webhook); GitHub's App stays as it is.
- Dev and CI run a real Gitea and Forgejo for end-to-end tests; GitLab's API is tested against a
  recording of its responses, and gitlab.com by hand before a release.
