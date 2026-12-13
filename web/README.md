# Servera dashboard

The web dashboard for Servera: a React single-page app that talks to the control plane's
JSON API (`/api/v1`). The production build is embedded into the Go binary (`web/embed.go`
serves `web/dist` with an SPA fallback), so there is no separate web server to run.

## Stack

React 19 + TypeScript (strict), Vite, Tailwind CSS v4, TanStack Router (code-based routes)
and TanStack Query, `@xyflow/react` for the project canvas, Radix primitives (dialog,
dropdown menu, tabs, tooltip), `cmdk` for the command palette, `sonner` for toasts,
`lucide-react` icons and Inter (self-hosted through `@fontsource-variable/inter`).

## Development

Requirements: Node.js 22+ and a running control plane (API on `http://localhost:8080`).

```sh
cd web
npm install
npm run dev        # http://localhost:5173
```

The Vite dev server proxies `/api` to `http://localhost:8080` (override with
`SERVERA_API=http://host:port npm run dev`). The proxy keeps the browser's `Host`, so the
API's same-origin check for mutating requests passes, and it never buffers server-sent
events (`text/event-stream`), so live logs stream in real time. The control plane also
allows `http://localhost:5173` as a development origin.

Useful scripts:

| Command             | What it does                                         |
| ------------------- | ---------------------------------------------------- |
| `npm run dev`       | Dev server with hot reload on port 5173              |
| `npm run build`     | Type-check (`tsc -b`) and build into `web/dist`      |
| `npm run lint`      | ESLint (typescript-eslint, React hooks rules)        |
| `npm run typecheck` | Type-check only                                      |
| `npm run preview`   | Serve the built `dist/` locally                      |

## Production build

```sh
npm run build
```

The output goes to `web/dist` (the directory is emptied first; `web/embed.go` lives
outside it). Rebuild the Go binary afterwards so it embeds the new files. Hashed files in
`dist/assets/` are served with immutable caching; `index.html` with `no-cache`.

## Layout

```
src/
  app/          router, query client, app shell (top bar), shortcuts dialog
  components/   shared UI: ui/ primitives (Button, Dialog, Tabs, ...), ServiceIcon
  features/
    agents/     connecting an AI agent or a CLI (MCP)
    auth/       setup (first run), login, CLI login, invitations
    compose/    import from a Docker Compose file
    database/   a database service's Database tab: data, query, health
    logs/       the environment's logs page
    new/        starting a project
    nodes/      nodes page
    observability/  the environment's dashboard of charts and logs
    project/    project page: canvas, environment switcher, command palette, settings
    projects/   projects grid, import from Railway
    service/    service side panel and its tabs (deployments, logs, variables,
                metrics, settings, backups)
    settings/   the installation's and the user's settings
    variables/  variables editor (shared by service and shared variables)
    volume/     a volume's panel and backups
    welcome/    the steps after the first run
  lib/
    api.ts      the only module that calls the API (typed functions + SSE URLs)
    types.ts    JSON shapes of the API
    queries.ts  every query key, and the queries and mutations that more than one
                feature area uses
    format.ts   dates, times, durations and sizes
    logStreams.ts  EventSource hooks for build/deploy and runtime logs
```

## Data and feedback

- **Query keys come from `keys`** in `lib/queries.ts`, also for queries that live next to their
  screen, so that every invalidation names the same key as the query it refreshes. ESLint reports
  a key written in place (`eslint/noInlineQueryKey.js`), except in the files `eslint.config.js`
  lists as not moved yet.
- **A query or mutation lives next to the one screen that uses it.** Once a second feature area
  uses it, it moves to `lib/queries.ts`; cache updates go with it, and each screen adds its own
  effects with `mutate(input, { onSuccess })`.
- **Errors of mutations are shown by the global handler** in `app/queryClient.ts`, as a toast. A
  screen that shows the error itself, inline in a form, marks the mutation `meta: { silent: true }`
  and says so in a short comment.
- **Dates and times go through `lib/format.ts`**, which writes them in one locale, `en-GB`: English
  words, the day before the month and a 24-hour clock. A format it lacks is added there.
- **Copying goes through `CopyButton`, `CopyField` or `CopyInline`**; a control of another shape
  uses their `useCopy` from `lib/clipboard.ts`.

## Styling and theming

All colors, radii and shadows are CSS variables defined in `src/index.css` (`:root` /
`[data-theme='dark']` and `[data-theme='light']`) and mapped to Tailwind utilities through
`@theme inline` (`bg-surface`, `text-fg-muted`, `border-border`, `bg-accent`, ...). To
restyle the dashboard, change the variables; components never hard-code colors (except
brand colors of database engines and Docker in `ServiceIcon`).

The theme defaults to dark. The theme menu in the top bar switches between dark, light and
system (follows `prefers-color-scheme`); the choice is stored in `localStorage`.

## Keyboard shortcuts

- `⌘K` / `Ctrl+K`: command palette (create a service, jump to a service)
- `Esc`: close the service panel
- `1`–`6`: switch tabs in the service panel
- `?`: show all shortcuts
