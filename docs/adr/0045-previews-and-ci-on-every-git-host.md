# 0045. Previews and Wait for CI on every Git host

- **Status:** Accepted
- **Date:** 2026-12-12

## Context

Pull request previews ([ADR 0041](0041-pull-request-previews.md)) and Wait for CI read GitHub only:
the preview reconciler lists a repository's pull requests and keeps one comment on each through
GitHub's API, and the CI waiter reads a commit's check runs and statuses there. ADR 0044 connected
GitLab, Gitea and Forgejo for builds, deploys on push and commit statuses, and left these two out.
Both are the same idea on every host: a change request (a pull request; GitLab's merge request) with
a head branch, a base branch and a conversation, and a commit whose CI reports a state.

## Decision

1. **One small Git host interface** (`gitHost`) carries what previews and Wait for CI need from a
   host: the open change requests of a repository, writing the one preview comment on a change
   request, and a commit's CI results. GitHub (its App, the static token, or anonymously) and each
   Git connection implement it. The preview reconciler and the CI waiter only see the interface; the
   GitHub code paths keep their behaviour (anonymous polling every fifth round, the App's
   permissions, the same messages).
2. **A repository is found by its service's source**, as for builds (ADR 0044): `owner/name` on
   GitHub, otherwise the clone URL, whose host picks the connection given to the project's workspace.
   A preview remembers its repository the same way (`owner/name` for GitHub, as today, the clone
   URL without `.git` elsewhere), so existing previews keep their rows and no migration is needed.
3. **What each host reads:**

   | | GitHub | GitLab | Gitea, Forgejo |
   |---|---|---|---|
   | Open change requests | pull requests | merge requests (`iid` is the number) | pull requests |
   | From a fork | head repository differs | source project differs | head repository differs |
   | Preview comment | issue comment | merge request note | issue comment |
   | CI results | check runs and commit statuses | the commit's statuses (pipeline jobs and external statuses) | the commit's statuses (Actions and external) |

   A GitLab job allowed to fail does not fail CI; a manual or skipped job does not hold it.
   Servera's own statuses (`servera/…`) are left out everywhere, as on GitHub. Fork change requests
   get no preview, as on GitHub: their branch is not in the repository the token reads.
4. **Webhooks wake the reconcilers.** The hooks Servera makes (ADR 0044) also subscribe to change
   request events (merge request / pull request) and CI events (GitLab pipelines, Gitea and Forgejo
   statuses), verified with the same secret; they only wake the preview reconciler or the CI waiter,
   which then read the host's API. Without webhooks both poll, as for GitHub. (ADR 0044's hooks have
   not shipped in a release, so no hook needs updating.)
5. **The comment's links must open where it is read:** the comment is written when the installation
   is reachable from the internet, or when the connection is on a private network with it (the
   commit status rule of ADR 0044).

## Alternatives considered

- **A full provider abstraction over all GitHub code** (App installation, repositories, avatars).
  Most of it is GitHub's alone; the interface covers only what previews and CI share, and grows
  when another shared feature needs it.
- **GitLab's pipeline status instead of its commit statuses.** One state per pipeline is simpler,
  but external statuses (another CI posting to GitLab) would be missed; the statuses list carries
  both, per job.
- **Separate webhook endpoints per event.** One endpoint per connection with the event in its
  header keeps a single hook and secret per repository.

## Consequences

- `previews.go` and `waitci.go` call the interface; `gitconn.go` gains change requests, comments and
  CI results for GitLab and Gitea/Forgejo.
- `scripts/git-providers-test.sh` covers previews and Wait for CI against real Gitea and Forgejo;
  GitLab's side is covered by unit tests against recorded API responses.
