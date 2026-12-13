import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  lazyRouteComponent,
  Outlet,
  redirect,
} from '@tanstack/react-router'
import type { QueryClient } from '@tanstack/react-query'
import { isApiError } from '@/lib/api'
import { meQuery, setupQuery } from '@/lib/queries'
import { LoginPage } from '@/features/auth/LoginPage'
import { SetupPage } from '@/features/auth/SetupPage'
import { CliLoginPage } from '@/features/auth/CliLoginPage'
import { InvitePage } from '@/features/auth/InvitePage'
import { WelcomePage } from '@/features/welcome/WelcomePage'
import { WELCOME_STEPS, type WelcomeStep } from '@/features/welcome/steps'
import { NodesPage } from '@/features/nodes/NodesPage'
import { ProjectsPage } from '@/features/projects/ProjectsPage'
import { SettingsPage } from '@/features/settings/SettingsPage'
import { AppShell } from './AppShell'
import { MarkLoader } from './Logo'
import { NotFound, RouteError } from './RouteStates'
import { queryClient } from './queryClient'

interface RouterContext {
  queryClient: QueryClient
}

const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: Outlet,
  notFoundComponent: NotFound,
  errorComponent: RouteError,
})

const setupRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/setup',
  beforeLoad: async ({ context }) => {
    const s = await context.queryClient.fetchQuery(setupQuery)
    if (!s.needsSetup) throw redirect({ to: '/login' })
  },
  component: SetupPage,
})

const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/login',
  validateSearch: (s: Record<string, unknown>): { redirect?: string } => ({
    redirect: typeof s.redirect === 'string' && s.redirect.startsWith('/') ? s.redirect : undefined,
  }),
  beforeLoad: async ({ context }) => {
    const s = await context.queryClient.fetchQuery(setupQuery)
    if (s.needsSetup) throw redirect({ to: '/setup' })
  },
  component: LoginPage,
})

// Approval page for `servera login`. It needs a session but renders outside the app shell.
const cliLoginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/cli-login',
  validateSearch: (s: Record<string, unknown>): { code?: string } => ({
    code: typeof s.code === 'string' ? s.code : undefined,
  }),
  beforeLoad: async ({ context, location }) => {
    const s = await context.queryClient.ensureQueryData(setupQuery)
    if (s.needsSetup) throw redirect({ to: '/setup' })
    try {
      await context.queryClient.ensureQueryData(meQuery)
    } catch (err) {
      if (isApiError(err) && err.status === 401) throw redirect({ to: '/login', search: { redirect: location.href } })
      throw err
    }
  },
  component: CliLoginPage,
})

// Joining a workspace from an invitation link (ADR 0043): public, outside the app shell.
const inviteRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/invite/$token',
  component: function Invite() {
    const { token } = inviteRoute.useParams()
    return <InvitePage token={token} />
  },
})

// The steps after creating the owner (features/welcome). Signed in, outside the app shell.
const welcomeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/welcome',
  validateSearch: (s: Record<string, unknown>): { step?: WelcomeStep } => ({
    step: WELCOME_STEPS.includes(s.step as WelcomeStep) ? (s.step as WelcomeStep) : undefined,
  }),
  beforeLoad: async ({ context, location }) => {
    const s = await context.queryClient.ensureQueryData(setupQuery)
    if (s.needsSetup) throw redirect({ to: '/setup' })
    try {
      await context.queryClient.ensureQueryData(meQuery)
    } catch (err) {
      if (isApiError(err) && err.status === 401) throw redirect({ to: '/login', search: { redirect: location.href } })
      throw err
    }
  },
  component: WelcomePage,
})

const appRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: 'app',
  beforeLoad: async ({ context, location }) => {
    const s = await context.queryClient.ensureQueryData(setupQuery)
    if (s.needsSetup) throw redirect({ to: '/setup' })
    try {
      await context.queryClient.ensureQueryData(meQuery)
    } catch (err) {
      if (isApiError(err) && err.status === 401) {
        throw redirect({ to: '/login', search: { redirect: location.href === '/' ? undefined : location.href } })
      }
      throw err
    }
  },
  component: AppShell,
})

const projectsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/',
  component: ProjectsPage,
})

// The projects list lives at "/"; "/projects" is what people type, and what a project's own address
// starts with.
const projectsAliasRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/projects',
  beforeLoad: () => {
    throw redirect({ to: '/' })
  },
})

const nodesRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/nodes',
  component: NodesPage,
})

const settingsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/settings',
  component: SettingsPage,
})

const newProjectRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/new',
  component: lazyRouteComponent(() => import('@/features/new/NewProjectPage'), 'NewProjectPage'),
})

export const composeImportRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/import/compose',
  // project: the project the services join; without it, the import makes a new project.
  validateSearch: (s: Record<string, unknown>): { project?: string } => ({
    project: typeof s.project === 'string' ? s.project : undefined,
  }),
  component: lazyRouteComponent(() => import('@/features/compose/ComposeImportPage'), 'ComposeImportPage'),
})

const agentsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/agents',
  component: lazyRouteComponent(() => import('@/features/agents/AgentsPage'), 'AgentsPage'),
})

export const SERVICE_TABS = ['overview', 'database', 'deployments', 'logs', 'terminal', 'variables', 'metrics', 'settings', 'backups', 'bucket'] as const
export type ServiceTab = (typeof SERVICE_TABS)[number]

export interface ProjectSearch {
  env?: string
  service?: string
  tab?: ServiceTab
  deployment?: string
  /** A Settings section to bring into view once (from a "needs attention" item). */
  section?: string
  /** A volume open in its own sheet, instead of a service. */
  volume?: string
}

export const projectRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/projects/$projectId',
  validateSearch: (s: Record<string, unknown>): ProjectSearch => ({
    env: typeof s.env === 'string' ? s.env : undefined,
    service: typeof s.service === 'string' ? s.service : undefined,
    tab: SERVICE_TABS.includes(s.tab as ServiceTab) ? (s.tab as ServiceTab) : undefined,
    deployment: typeof s.deployment === 'string' ? s.deployment : undefined,
    section: typeof s.section === 'string' && /^[a-z-]{1,32}$/.test(s.section) ? s.section : undefined,
    volume: typeof s.volume === 'string' ? s.volume : undefined,
  }),
  // The canvas (React Flow) and command palette load on demand.
  component: lazyRouteComponent(() => import('@/features/project/ProjectPage'), 'ProjectPage'),
})

export const PROJECT_SECTIONS = ['general', 'variables', 'environments', 'previews', 'tokens', 'webhooks', 'danger'] as const
export type ProjectSection = (typeof PROJECT_SECTIONS)[number]

// A project's settings are pages of their own, beside its canvas (experience.md, "Project").
export const projectSettingsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/projects/$projectId/settings',
  validateSearch: (s: Record<string, unknown>): { env?: string; section?: ProjectSection } => ({
    env: typeof s.env === 'string' ? s.env : undefined,
    section: PROJECT_SECTIONS.includes(s.section as ProjectSection) ? (s.section as ProjectSection) : undefined,
  }),
  component: lazyRouteComponent(() => import('@/features/project/settings/SettingsPage'), 'SettingsPage'),
})

const envSearch = (s: Record<string, unknown>): { env?: string } => ({ env: typeof s.env === 'string' ? s.env : undefined })

// Places of a project beside the canvas (experience.md, "Project"): one per icon in its rail.
export const projectObservabilityRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/projects/$projectId/observability',
  validateSearch: envSearch,
  component: lazyRouteComponent(() => import('@/features/observability/ObservabilityPage'), 'ObservabilityPage'),
})

export interface LogsSearch {
  env?: string
  /** The search, in the log query language (docs/guides/logs.md). */
  q?: string
  /** A relative range (15m, 1h…) or, with until, a start as RFC 3339. */
  from?: string
  until?: string
  /** A line to open with the lines around it (permalinks). */
  log?: number
}

export const projectLogsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/projects/$projectId/logs',
  validateSearch: (s: Record<string, unknown>): LogsSearch => ({
    env: typeof s.env === 'string' ? s.env : undefined,
    q: typeof s.q === 'string' && s.q ? s.q : undefined,
    from: typeof s.from === 'string' ? s.from : undefined,
    until: typeof s.until === 'string' ? s.until : undefined,
    log: typeof s.log === 'number' ? s.log : typeof s.log === 'string' && /^\d+$/.test(s.log) ? Number(s.log) : undefined,
  }),
  component: lazyRouteComponent(() => import('@/features/logs/LogsPage'), 'LogsPage'),
})

const routeTree = rootRoute.addChildren([
  setupRoute,
  loginRoute,
  cliLoginRoute,
  inviteRoute,
  welcomeRoute,
  appRoute.addChildren([
    projectsRoute,
    projectsAliasRoute,
    newProjectRoute,
    composeImportRoute,
    nodesRoute,
    agentsRoute,
    settingsRoute,
    projectRoute,
    projectSettingsRoute,
    projectObservabilityRoute,
    projectLogsRoute,
  ]),
])

export const router = createRouter({
  routeTree,
  context: { queryClient },
  defaultPreload: 'intent',
  defaultPreloadStaleTime: 0,
  scrollRestoration: true,
  // A page that takes longer than a moment to load shows the mark opening and closing its road;
  // a quick one shows nothing, and once shown it stays long enough not to flicker.
  defaultPendingComponent: () => <MarkLoader className="min-h-dvh" />,
  defaultPendingMs: 400,
  defaultPendingMinMs: 600,
})

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}
