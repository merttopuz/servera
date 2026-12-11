import { Link, useNavigate } from '@tanstack/react-router'
import { ArrowUpDown, Check, ChevronDown, Download, LayoutGrid, List, Plus, Search, Star } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ServiceIcon } from '@/components/ServiceIcon'
import { OffsiteNotice } from '@/features/welcome/OffsiteNotice'
import { SetupChecklist } from '@/features/welcome/SetupChecklist'
import { Button } from '@/components/ui/Button'
import { ErrorState } from '@/components/ui/EmptyState'
import { Kbd } from '@/components/ui/Kbd'
import { Tooltip } from '@/components/ui/Tooltip'
import { MenuContent, MenuItem, MenuRoot, MenuTrigger } from '@/components/ui/Menu'
import { Skeleton } from '@/components/ui/Skeleton'
import { errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { useToggleFavorite } from '@/lib/favorites'
import { relativeTime } from '@/lib/format'
import { isTypingTarget } from '@/lib/platform'
import { useProjects } from '@/lib/queries'
import { useWorkspace } from '@/lib/workspace'
import type { EnvironmentSummary, ProjectListItem, SourceConfig } from '@/lib/types'
import { ImportRailwayDialog } from './ImportRailwayDialog'

type Sort = 'activity' | 'name' | 'created'
type View = 'grid' | 'list'
const SORTS: Record<Sort, string> = { activity: 'Recent Activity', name: 'Name', created: 'Date Created' }

function usePref<T extends string>(key: string, initial: T): [T, (v: T) => void] {
  const [v, setV] = useState<T>(() => (localStorage.getItem(key) as T | null) ?? initial)
  return [v, (next: T) => (localStorage.setItem(key, next), setV(next))]
}

/** The latest thing that happened in a project: its newest deployment, else its last edit. */
function lastActivity(p: ProjectListItem): number {
  const at = (p.preview ?? []).reduce((m, s) => Math.max(m, s.at ? new Date(s.at).getTime() : 0), 0)
  return Math.max(at, new Date(p.updatedAt).getTime())
}

/**
 * Projects (experience.md, "Projects"): every project as a card with a glance at what it runs and
 * whether its services are online, starred ones first, searchable and sortable; or as a list.
 */
export function ProjectsPage() {
  const projects = useProjects()
  const toggleFavorite = useToggleFavorite()
  const [importOpen, setImportOpen] = useState(false)
  const navigate = useNavigate()
  const newProject = () => void navigate({ to: '/new' })
  const [query, setQuery] = useState('')
  const [onlyFailing, setOnlyFailing] = useState(false)
  const [sort, setSort] = usePref<Sort>('servera.projects.sort', 'activity')
  const [view, setView] = usePref<View>('servera.projects.view', 'grid')
  const search = useRef<HTMLInputElement>(null)

  // The last welcome step links here with #import or #new to open that dialog.
  useEffect(() => {
    const open = { '#import': () => setImportOpen(true), '#new': newProject }[window.location.hash]
    if (open) {
      open()
      window.history.replaceState(null, '', window.location.pathname + window.location.search)
    }
  }, [])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.metaKey || e.ctrlKey || isTypingTarget(e.target)) return
      e.preventDefault()
      search.current?.focus()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  // The current workspace's projects (ADR 0042); search and status in the bar cover every workspace.
  const { current } = useWorkspace()
  const all = useMemo(() => (projects.data ?? []).filter((p) => !current || p.workspaceId === current.id), [projects.data, current])
  const failing = all.filter((p) => p.failing > 0).length
  const list = useMemo(() => {
    const q = query.trim().toLowerCase()
    const rows = all.filter(
      (p) =>
        (!onlyFailing || p.failing > 0) &&
        (!q || p.name.toLowerCase().includes(q) || p.description.toLowerCase().includes(q) || (p.preview ?? []).some((s) => s.name.toLowerCase().includes(q))),
    )
    const by: Record<Sort, (a: ProjectListItem, b: ProjectListItem) => number> = {
      activity: (a, b) => lastActivity(b) - lastActivity(a),
      name: (a, b) => a.name.localeCompare(b.name),
      created: (a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime(),
    }
    return rows.sort(by[sort])
  }, [all, query, onlyFailing, sort])
  const starred = list.filter((p) => p.favorite)
  const rest = list.filter((p) => !p.favorite)

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-[1240px] px-10 pt-8 pb-24">
        <h1 className="sr-only">Projects</h1>
        <SetupChecklist />
        <OffsiteNotice />
        {all.length > 0 && (
          <div className="mb-8 flex items-center gap-2 text-[13px]">
            <div className="relative w-72">
              <Search className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-fg-subtle" aria-hidden />
              <input
                ref={search}
                aria-label="Filter projects"
                placeholder={`Filter ${all.length} projects`}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Escape') {
                    setQuery('')
                    e.currentTarget.blur()
                  }
                }}
                className="h-9 w-full rounded-[10px] bg-[var(--field)] pr-9 pl-8.5 text-[13px] shadow-[inset_0_0_0_1px_var(--border-strong)] outline-none placeholder:text-fg-subtle focus:shadow-[inset_0_0_0_1px_var(--fg-subtle),0_0_0_4px_var(--accent-soft)]"
              />
              {!query && <Kbd className="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2">/</Kbd>}
            </div>
            {failing > 0 && (
              <button
                type="button"
                aria-pressed={onlyFailing}
                onClick={() => setOnlyFailing((v) => !v)}
                className={cn(
                  'inline-flex h-9 items-center gap-2 rounded-[10px] px-3 font-medium transition-colors',
                  onlyFailing ? 'bg-surface-3 text-fg' : 'text-fg-muted hover:bg-surface-2 hover:text-fg',
                )}
              >
                <span className="size-2 rounded-full bg-danger" aria-hidden />
                {failing} failing
              </button>
            )}
            <MenuRoot>
              <MenuTrigger className="inline-flex h-9 items-center gap-1.5 rounded-[10px] px-3 font-medium text-fg-muted hover:bg-surface-2 hover:text-fg data-[state=open]:bg-surface-2">
                <ArrowUpDown className="size-3.5" />
                {SORTS[sort]}
                <ChevronDown className="size-3.5" />
              </MenuTrigger>
              <MenuContent align="start">
                {(Object.keys(SORTS) as Sort[]).map((k) => (
                  <MenuItem key={k} onSelect={() => setSort(k)}>
                    <span className="flex-1">{SORTS[k]}</span>
                    {sort === k && <Check className="size-3.5" />}
                  </MenuItem>
                ))}
              </MenuContent>
            </MenuRoot>
            <div className="ml-auto flex items-center gap-2">
              <div className="flex h-9 items-center rounded-[10px] bg-surface-2 p-0.5" role="radiogroup" aria-label="View">
                {(
                  [
                    ['grid', <LayoutGrid key="g" className="size-4" />, 'Grid'],
                    ['list', <List key="l" className="size-4" />, 'List'],
                  ] as const
                ).map(([id, icon, label]) => (
                  <button
                    key={id}
                    type="button"
                    role="radio"
                    aria-checked={view === id}
                    aria-label={label}
                    title={label}
                    onClick={() => setView(id)}
                    className={cn('inline-flex h-8 w-9 items-center justify-center rounded-[8px] transition-colors', view === id ? 'bg-surface-3 text-fg' : 'text-fg-muted hover:text-fg')}
                  >
                    {icon}
                  </button>
                ))}
              </div>
              <Button variant="primary" icon={<Plus className="size-4" />} onClick={newProject}>
                New
              </Button>
            </div>
          </div>
        )}

        {projects.isPending ? (
          <div className="mt-[68px] grid grid-cols-[repeat(auto-fill,minmax(320px,1fr))] gap-5" role="status" aria-label="Loading projects">
            {Array.from({ length: 6 }, (_, i) => (
              <Skeleton key={i} className="h-[268px] rounded-[18px]" />
            ))}
          </div>
        ) : projects.isError ? (
          <ErrorState message={errorMessage(projects.error)} onRetry={() => void projects.refetch()} />
        ) : all.length === 0 ? (
          <FirstRun
            onNew={newProject}
            onImport={() => setImportOpen(true)}
            // A new workspace of someone with projects elsewhere is not their first app.
            workspace={(projects.data ?? []).length > 0 ? current?.name : undefined}
          />
        ) : list.length === 0 ? (
          <p className="py-20 text-center text-[14px] text-fg-muted">No projects match “{query}”.</p>
        ) : (
          <div className="flex flex-col gap-10">
            {starred.length > 0 && (
              <ProjectGroup title="Favorites" projects={starred} view={view} onStar={toggleFavorite} />
            )}
            {rest.length > 0 && (
              <ProjectGroup title={starred.length ? 'All Projects' : undefined} projects={rest} view={view} onStar={toggleFavorite} />
            )}
          </div>
        )}
      </div>
      <ImportRailwayDialog open={importOpen} onOpenChange={setImportOpen} />
    </div>
  )
}

// ---- pieces -----------------------------------------------------------------------------------

const statusDot: Record<string, string> = {
  failed: 'bg-danger',
  crashed: 'bg-danger',
  queued: 'bg-warning',
  building: 'bg-warning',
  deploying: 'bg-warning',
}

type Preview = NonNullable<ProjectListItem['preview']>[number]

/**
 * The services a preview of `slots` tiles shows. When there are more, the last tile is "+N", so the
 * grid keeps its shape; failing and deploying services are among the ones shown, in their order.
 */
function fitPreview(services: Preview[], slots: number): { shown: Preview[]; more: number } {
  if (services.length <= slots) return { shown: services, more: 0 }
  const room = slots - 1
  const rank = (p: Preview) => (p.status === 'failed' || p.status === 'crashed' ? 0 : statusDot[p.status ?? ''] ? 1 : 2)
  const keep = new Set([...services].sort((a, b) => rank(a) - rank(b)).slice(0, room))
  return { shown: services.filter((p) => keep.has(p)), more: services.length - room }
}

/** The "+N" tile: the services a preview leaves out, shaped like the tiles beside it. */
function MoreTile({ n, size = 'md' }: { n: number; size?: 'md' | 'sm' }) {
  return (
    <span
      className={cn(
        'flex shrink-0 items-center justify-center bg-surface-2 font-medium text-fg-muted tabular-nums shadow-[inset_0_0_0_1px_var(--border)]',
        size === 'md' ? 'size-12 rounded-[14px] text-[13px]' : 'size-8 rounded-[9px] text-[11.5px]',
      )}
      aria-label={`${n} more`}
    >
      +{n}
    </span>
  )
}
type Star = (p: ProjectListItem) => void

function ProjectGroup({ title, projects, view, onStar }: { title?: string; projects: ProjectListItem[]; view: View; onStar: Star }) {
  return (
    <section>
      {title && <h2 className="mb-4 px-1 text-[13px] font-semibold text-fg-muted">{title}</h2>}
      {view === 'grid' ? (
        <ul className="grid grid-cols-[repeat(auto-fill,minmax(320px,1fr))] gap-5">
          {projects.map((p) => (
            // Each card keeps its name across the move between groups, so it glides there.
            <li key={p.id} style={{ viewTransitionName: `project-${p.id}` }}>
              <ProjectCard project={p} onStar={() => onStar(p)} />
            </li>
          ))}
        </ul>
      ) : (
        <ProjectTable projects={projects} onStar={onStar} />
      )}
    </section>
  )
}

/** A service in its logo; hover names it, a click opens it in its project. */
function ServiceTile({ projectId, s, size = 'md' }: { projectId: string; s: Preview; size?: 'md' | 'sm' }) {
  const dot = statusDot[s.status]
  const state = !s.status ? 'not deployed' : s.status === 'active' ? 'online' : s.status === 'removed' ? 'stopped' : s.status
  return (
    <Tooltip content={`${s.name} · ${state}`}>
      <Link
        to="/projects/$projectId"
        params={{ projectId }}
        search={{ service: s.id }}
        aria-label={`Open ${s.name}`}
        className={cn(
          'relative z-10 flex shrink-0 items-center justify-center bg-surface shadow-[0_0_0_0.5px_var(--border-strong),0_2px_8px_-3px_rgb(0_0_0/0.35)] transition-transform duration-150 hover:scale-[1.06] focus-visible:scale-[1.06]',
          size === 'md' ? 'size-12 rounded-[14px]' : 'size-8 rounded-[9px]',
          (!s.status || s.status === 'removed') && 'opacity-60',
        )}
      >
        <ServiceIcon
          service={{ kind: s.kind, template: s.template, icon: s.icon }}
          source={{ type: s.sourceType } as SourceConfig}
          size={size === 'md' ? 'lg' : 'sm'}
          // A tile of its own here: the mark sits inside it, not to its edges.
          className={size === 'md' ? 'size-7 [&_img]:size-7 [&_span]:size-7 [&_svg]:size-6' : 'size-[18px] [&_img]:size-[18px] [&_span]:size-[18px] [&_svg]:size-4'}
        />
        {dot && (
          <span
            aria-hidden
            className={cn('absolute -top-1 -right-1 rounded-full ring-2 ring-surface-2', dot, size === 'md' ? 'size-3' : 'size-2', dot === 'bg-warning' && 'animate-pulse-dot')}
          />
        )}
      </Link>
    </Tooltip>
  )
}

/** "production · 4/4 online", or what is wrong there; other environments as "+1". */
function EnvLine({ envs }: { envs: EnvironmentSummary[] }) {
  if (envs.length === 0) return <span className="text-fg-subtle">No environments</span>
  const worst = [...envs].sort((a, b) => b.failing - a.failing || b.deploying - a.deploying)[0]
  const main = worst.failing || worst.deploying ? worst : envs[0]
  const tone = main.failing ? 'bg-danger' : main.deploying ? 'bg-warning animate-pulse-dot' : main.services && main.running === main.services ? 'bg-success' : 'bg-fg-subtle'
  const text = main.failing
    ? `${main.failing} failed`
    : main.deploying
      ? 'deploying'
      : main.services === 0
        ? 'no services'
        : `${main.running}/${main.services} online`
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      <span className={cn('size-1.5 shrink-0 rounded-full', tone)} aria-hidden />
      <span className="truncate">
        <span className="text-fg">{main.name}</span>
        <span className={main.failing ? 'text-danger' : undefined}> · {text}</span>
      </span>
      {envs.length > 1 && (
        <span className="shrink-0 text-fg-subtle" title={envs.filter((e) => e !== main).map((e) => e.name).join(', ')}>
          +{envs.length - 1}
        </span>
      )}
    </span>
  )
}

function StarButton({ on, onClick, name }: { on: boolean; onClick: () => void; name: string }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      aria-label={on ? `Remove ${name} from favorites` : `Add ${name} to favorites`}
      title={on ? 'Remove from Favorites' : 'Add to Favorites'}
      onClick={(e) => {
        e.preventDefault()
        e.stopPropagation()
        onClick()
      }}
      className={cn(
        'pointer-events-auto relative z-10 inline-flex size-8 shrink-0 items-center justify-center rounded-[9px] transition-[opacity,color,background-color] hover:bg-surface-3',
        on ? 'text-warning' : 'text-fg-subtle opacity-0 group-hover:opacity-100 focus-visible:opacity-100 hover:text-fg',
      )}
    >
      <Star className={cn('size-4', on && 'fill-current')} />
    </button>
  )
}

function ProjectCard({ project: p, onStar }: { project: ProjectListItem; onStar: () => void }) {
  const services = p.preview ?? []
  const { shown, more } = fitPreview(services, 8)
  return (
    <article className="group relative flex flex-col rounded-[20px] bg-surface-2/50 p-2.5 shadow-[inset_0_0_0_1px_var(--border)] transition-[background-color,box-shadow,transform] duration-200 hover:-translate-y-px hover:bg-surface-2/80 hover:shadow-[inset_0_0_0_1px_var(--border-strong),0_20px_44px_-26px_rgb(0_0_0/0.55)]">
      {/* The whole card opens the project; the star and the service tiles sit above this link. */}
      <Link to="/projects/$projectId" params={{ projectId: p.id }} search={{}} aria-label={`Open ${p.name}`} className="absolute inset-0 rounded-[20px]" />
      <div className="pointer-events-none flex items-start gap-2 px-3 pt-2.5 pb-3">
        <div className="min-w-0 flex-1">
          <h3 className="truncate text-[15.5px] font-semibold">{p.name}</h3>
          <p className="mt-0.5 truncate text-[12.5px] text-fg-muted">{p.description || '\u00a0'}</p>
        </div>
        <StarButton on={p.favorite} onClick={onStar} name={p.name} />
      </div>
      <div className="pointer-events-none flex h-[172px] items-center justify-center rounded-[14px] bg-bg/70 bg-[radial-gradient(circle,color-mix(in_oklab,var(--fg)_22%,transparent)_1px,transparent_1.3px)] bg-[length:11px_11px] bg-center px-6 shadow-[inset_0_0_0_1px_var(--border)]">
        {services.length === 0 ? (
          <span className="rounded-full bg-surface-2 px-3 py-1 text-[12.5px] text-fg-subtle">No services yet</span>
        ) : (
          <div className="pointer-events-auto flex max-w-[260px] flex-wrap items-center justify-center gap-3">
            {shown.map((s) => (
              <ServiceTile key={s.id} projectId={p.id} s={s} />
            ))}
            {more > 0 && <MoreTile n={more} />}
          </div>
        )}
      </div>
      <div className="pointer-events-none flex items-center gap-3 px-3 pt-3 pb-1.5 text-[12.5px] text-fg-muted">
        <EnvLine envs={p.environments ?? []} />
        <span className="ml-auto shrink-0 text-fg-subtle">{relativeTime(new Date(lastActivity(p)).toISOString())}</span>
      </div>
    </article>
  )
}

const TABLE_COLS = 'grid-cols-[minmax(0,1.6fr)_minmax(0,1.4fr)_minmax(0,1.4fr)_7rem_2rem]'

function ProjectTable({ projects, onStar }: { projects: ProjectListItem[]; onStar: Star }) {
  return (
    <div className="overflow-hidden rounded-[20px] bg-surface-2/50 shadow-[inset_0_0_0_1px_var(--border)]">
      <div className={cn('grid gap-4 border-b border-border px-5 py-3 text-[12px] font-medium text-fg-subtle', TABLE_COLS)}>
        <span>Project</span>
        <span>Services</span>
        <span>Status</span>
        <span className="text-right">Activity</span>
        <span />
      </div>
      <ul className="divide-y divide-border">
        {projects.map((p) => {
          const services = p.preview ?? []
          const fit = fitPreview(services, 6)
          return (
            <li key={p.id} style={{ viewTransitionName: `project-${p.id}` }} className="group relative">
              <Link to="/projects/$projectId" params={{ projectId: p.id }} search={{}} aria-label={`Open ${p.name}`} className="absolute inset-0 transition-colors hover:bg-surface-3/40" />
              <div className={cn('pointer-events-none relative grid items-center gap-4 px-5 py-3.5', TABLE_COLS)}>
                <span className="min-w-0">
                  <span className="block truncate text-[14px] font-medium">{p.name}</span>
                  {p.description && <span className="block truncate text-[12px] text-fg-muted">{p.description}</span>}
                </span>
                <span className="pointer-events-auto flex min-w-0 items-center gap-1.5 overflow-hidden">
                  {fit.shown.map((s) => (
                    <ServiceTile key={s.id} projectId={p.id} s={s} size="sm" />
                  ))}
                  {fit.more > 0 && <MoreTile n={fit.more} size="sm" />}
                  {services.length === 0 && <span className="text-[12.5px] text-fg-subtle">None</span>}
                </span>
                <span className="min-w-0 text-[12.5px] text-fg-muted">
                  <EnvLine envs={p.environments ?? []} />
                </span>
                <span className="text-right text-[12.5px] text-fg-subtle">{relativeTime(new Date(lastActivity(p)).toISOString())}</span>
                <span className="pointer-events-auto">
                  <StarButton on={p.favorite} onClick={() => onStar(p)} name={p.name} />
                </span>
              </div>
            </li>
          )
        })}
      </ul>
    </div>
  )
}

/**
 * An empty installation shows the first step, with every way in (experience.md, "First run"); an
 * empty workspace of someone with projects elsewhere, the same ways in under its own name.
 */
function FirstRun({ onNew, onImport, workspace }: { onNew: () => void; onImport: () => void; workspace?: string }) {
  return (
    <div className="mx-auto mt-16 max-w-[620px] text-center animate-rise">
      <h2 className="text-[22px] font-semibold">{workspace ? `${workspace} has no projects yet` : 'Put your first app online'}</h2>
      <p className="mx-auto mt-2 max-w-md text-[15px] leading-relaxed text-fg-muted">
        {workspace
          ? 'Start one here, or move a project in from its settings.'
          : 'A project holds an app and everything it needs: databases, buckets, domains and environments.'}
      </p>
      <div className="mt-8 grid grid-cols-2 gap-4 text-left">
        <FirstRunChoice icon={<Plus className="size-5" />} title="New Project" text="Deploy a GitHub repository, a container image or a database." onClick={onNew} />
        <FirstRunChoice icon={<Download className="size-5" />} title="Import from Railway" text="Bring a whole project over, with its variables, domains and data." onClick={onImport} />
      </div>
    </div>
  )
}

function FirstRunChoice({ icon, title, text, onClick }: { icon: ReactNode; title: string; text: string; onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} className="rounded-[14px] bg-surface-2/60 p-5 shadow-[inset_0_0_0_1px_var(--border)] transition-colors hover:bg-surface-2">
      {icon}
      <h3 className="mt-3 text-[15px] font-semibold">{title}</h3>
      <p className="mt-1 text-[13px] text-fg-muted">{text}</p>
    </button>
  )
}
