# Builds

Servera builds every Git or uploaded (`servera up`) source on the node that runs it, with BuildKit
([ADR 0006](../adr/0006-builds.md)):

- **Railpack** (zero-config) when there is no Dockerfile: it detects Node, Python, Go, PHP, Ruby,
  Java, Rust, Elixir, Deno, .NET, static sites and more, like Railway.
- **Dockerfile** when the source has one at the configured path (default `Dockerfile`), or when the
  builder is set to `dockerfile`.
- **Static** only when the builder is set to `static`: a folder of files served as it is, with no
  build step ([below](#static-sites)).

Build settings come from the service (set in the dashboard, or with `servera.ts` and
`servera config apply`), and `railway.json` / `railway.toml` in the source override them
([config as code](config-as-code.md)). All variables are available to the build:
as BuildKit secrets with Railpack, as build arguments with a Dockerfile.

Per-language notes (versions, start commands, frameworks) are in the [languages guide](languages.md).

## Static sites

Pick **Static** (Settings → Build → Builder, or `builder: "static"` in `servera.ts`) for a site that
is already HTML, CSS and JS in the repository: a hand-written site, documentation generated and
committed, a landing page in a repository that also holds other code. Railpack serves such a site
on its own only when it finds `index.html` at the root, a `public/` folder or a `Staticfile`, and
not when the repository also has a `package.json` or another language's files; **Static** always
serves the folder you choose ([ADR 0048](../adr/0048-static-builder.md)).

- **Directory to serve** (`staticDir`): relative to the root directory, for example `public` or
  `docs/site`. Left empty, it is `public` when the source has that folder, and otherwise the root
  directory itself; `.` serves the root directory even when there is a `public` folder. Everything
  in the served folder can be downloaded, so with the root directory that includes files such as
  `package.json`; prefer a folder that holds only the site. It must exist in the source, and may
  contain only letters, digits and `. _ - @ + ~ /`.
- **Single-page app** (`spaFallback`, off by default): paths with no file are answered with
  `index.html`, so a client-side route such as `/settings/profile` loads on refresh. Off, a missing
  page is a 404 (or your `404.html`). With it on, `/health` also answers with `index.html` (still
  `200`), as with Railpack's own fallback.

The site is served by Caddy on `$PORT` with compression, common security headers and a `/health`
path, the same image Railpack builds for a static site it detects. `.git` and `.env` files are
never served. The build log says `Building as a static site from <dir>`, with the folder it chose. There is no build step,
so the build command is not used: a site that needs one (Vite, Astro, Hugo...) stays on Railpack,
which builds it and serves its output. Railpack's `RAILPACK_CONFIG_FILE`, `RAILPACK_INSTALL_CMD`,
`RAILPACK_BUILD_CMD` and `RAILPACK_START_CMD` variables are not passed to a static build, since
they would switch it back to another provider or replace Caddy. A `Caddyfile` at the root directory
replaces the generated one, and then the single-page app setting is yours to add to it.

## Dockerfile notes

- **Cache mounts are per service.** `RUN --mount=type=cache,target=/root/.npm` works as usual, and
  the cache is kept between builds of the same service. Servera prefixes the cache id with the
  service, so two services never share or overwrite each other's caches; you do not need to set
  `id=` yourself (an `id=` you set is kept, under the same prefix).
- **`# syntax=` lines are ignored.** Builds use the Dockerfile frontend bundled with BuildKit, which
  supports current Dockerfile syntax (heredocs, `RUN --mount`, `COPY --link`, and so on). Experimental
  `1-labs` features are not available.
- **Build steps reach the internet, not Servera.** `RUN` steps can download packages but cannot reach
  your databases or other services by their internal names: build-time migrations belong in a
  pre-deploy command, which runs inside the environment.

## Symlinks

Symlinks in the source that point outside it (for example to `/etc/...` on the build node) are
removed before the build, and each one is named in the build log. Symlinks inside the source, and
absolute links to paths that exist only in the image (such as `/app/node_modules/.bin/...`), are
kept.

## Root directory

For monorepos, set the service's root directory: the build context is that directory. It must be
inside the repository; a root directory that is a symlink out of the repository fails the build.
