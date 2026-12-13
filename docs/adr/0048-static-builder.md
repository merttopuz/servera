# 0048. A static builder

- **Status:** Accepted
- **Date:** 2026-12-13

## Context

A service built from a repository has two builders today: Railpack, which detects the language,
and a Dockerfile ([ADR 0006](0006-builds.md)). A plain static site (HTML, CSS and JS with no build
step, or a folder of generated files committed to the repository) is built only when Railpack
happens to detect it: an `index.html` at the root, a `public/` folder, a `Staticfile`, or the
`RAILPACK_STATIC_FILE_ROOT` variable, which nobody would guess. A repository that also has a
`package.json`, a `go.mod` or a `requirements.txt` is detected as that language instead, and its
site is not served. Other platforms offer "Static" as a build type next to Dockerfile.

The builder is a value people write into `servera.ts`, `servera.json` and API calls, so its name
and its settings are expensive to change once released (issue #46).

## Decision

1. **A third builder, `static`**, next to `railpack` and `dockerfile`, in the service's build
   settings, `servera.ts`, `servera.json` and the API. Two settings come with it:
   - `staticDir`: the directory to serve, relative to the service's root directory. Empty serves
     `public` when the source has that folder, otherwise the root directory (`.` asks for the root
     directory explicitly). The root also holds whatever else is in the repository, so it is served
     only when there is nothing more specific. The folder must be inside the source; a folder that
     is a symlink out of it fails the build, like the root directory. It may contain only letters,
     digits and `. _ - @ + ~ /`: Railpack writes it unquoted into its Caddyfile (`root * <dir>`),
     so whitespace, braces, quotes, `#` and control characters could add directives. The control
     plane validates it, and the agent checks it again before a build.
   - `spaFallback`: paths with no file are answered with `index.html`, for single-page apps whose
     router runs in the browser. Off by default, so a missing page is a 404.
2. **It is Railpack's `staticfile` provider, forced.** The agent selects the provider with a
   Railpack config file (`{"provider":"staticfile"}`) and points it at the directory with
   `RAILPACK_STATIC_FILE_ROOT`. The config file is written outside the source and handed to
   Railpack as a path relative to it, so it is never copied into the image. The image is the one
   Railpack builds for a static site it detects on its own: Caddy 2, the files, security headers,
   compression, `/health`, and the same build cache. There is one image path to maintain.
3. **No build step.** The build and start commands are not used with `static`, and neither are
   the variables that would undo the forced provider: `RAILPACK_CONFIG_FILE` (another config file,
   with its own provider), `RAILPACK_INSTALL_CMD`, `RAILPACK_BUILD_CMD` and `RAILPACK_START_CMD`. A site that needs a
   build (Vite, Astro, Hugo...) stays on Railpack, which detects those and serves their output.
4. **The fallback is added to Railpack's Caddyfile.** Railpack turns its fallback on only from a
   `Staticfile` in the source, so the agent extends the Caddyfile's `try_files` line in the plan.
   A `Staticfile` that already turns it on is respected; a source that brings its own Caddyfile is
   served with it as it is, and the build log says the fallback was not added.
5. **The build log says what happens:** "Building as a static site from <dir>", with the folder
   it chose.
6. **Agents that know it.** An agent from before this builder would build the service with plain
   Railpack and ignore the folder, so a repository with a `package.json` would run as a Node app.
   Agents announce `static-build` in their features, and the control plane refuses to build a
   static service on a server whose agent does not, asking to upgrade it.

## Alternatives considered

- **A minimal Caddy image built with BuildKit directly.** It would not depend on how Railpack
  selects providers, but it is a second way to build the same image, with its own Caddyfile and
  cache to keep in step with Railpack's. Railpack can be forced past its other providers, so this
  is not needed.
- **Telling people to set `RAILPACK_STATIC_FILE_ROOT`.** It does not help a repository that
  Railpack detects as another language first, and it is not discoverable.
- **Writing a `Staticfile` into the checkout** for the root and the fallback. It would be copied
  into the image and, with the root directory served, served as a page.
- **Nixpacks and buildpacks** as further build types: Railpack is Nixpacks' successor, and
  buildpacks need `pack` and a Docker daemon, which does not fit BuildKit builds and their
  isolation.

## Consequences

- A static site in any repository deploys by choosing **Static** and the directory, with no
  Dockerfile and no variables.
- A `railpack.json` in the source is not read by a static build; nothing in it applies to serving
  files. `railway.json` / `railway.toml` can still switch the builder for a deployment, as for the
  other builders.
- The fallback depends on the text of Railpack's Caddyfile. A test runs Railpack's real planner and
  fails if an upgrade changes the line, so the change is noticed when Railpack is upgraded.
