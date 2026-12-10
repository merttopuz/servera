# 0030. Stacks: ready-made projects of self-hosted apps

- **Status:** Accepted
- **Date:** 2026-12-09

## Context

Railway's "new project" offers templates: an app such as n8n or Umami, with the database it needs,
wired and deployed in one step. Servera offered databases and single images only, so starting n8n
meant knowing its image, its port, its database variables and which secrets it needs, and writing
the references by hand. People who self-host want exactly these apps.

Railway's templates are a marketplace anyone publishes to; a marketplace needs moderation, a
format stable enough for others, and trust in images nobody here has run.

## Decision

1. **A small catalog in the code.** `internal/server/stacks.go` lists the stacks Servera offers,
   each a set of services: an image with its port, volume, generated domain and variables, and the
   database templates it needs. Changing the catalog is a pull request with its test.
2. **Wired by references, with fresh secrets.** A stack's variables write `${{@db.PGHOST}}` for
   another of its services and `${{secret}}` for a secret. When the stack is created they become
   `${{<slug>.PGHOST}}` (the slug the service actually got, so a project that already has a
   "Postgres" gets a second one, named after the app) and a new 32-character secret. After
   creation the services are ordinary services: nothing ties them to the catalog.
3. **Every stack is tested end to end.** `TestStacksAreWired` checks that every reference names a
   service of the stack and a variable its database template sets, in a version Servera offers;
   `scripts/stacks-test.sh` creates each stack, waits until every service runs and requests the
   app on its domain. A stack that fails is fixed or removed.
4. **Shown where projects start.** The new-project palette's Template view and the project's Add
   palette list the stacks, with the app's mark, what it deploys and its licence.

## Alternatives considered

- **Importing Railway's templates:** their variables follow Railway's conventions and their images
  are unvetted; the importer already maps projects that exist.
- **A remote catalog fetched at run time:** new stacks without a release, but an installation would
  depend on an outside service and run what it says; the catalog ships with the release, like the
  version catalog ([ADR 0029](0029-pinned-images-and-version-catalog.md)).
- **Templates as `servera.ts` files:** the right format once people share their own; a stack can be
  expressed as one later without changing what it creates.

## Consequences

- The first stacks: n8n, Uptime Kuma, Umami, Metabase, Gitea, Ghost and Directus.
- An app's image is pinned by digest when it deploys and its updates are found like any image's
  (ADR 0029).
- Adding a stack costs its test run; the catalog stays small and trustworthy.
- A stack's Postgres can start with server settings its app requires (GlitchTip's
  `max_locks_per_transaction`), as `-c` options of the database's start command; afterwards they are
  that service's own, changed like any other start option.
