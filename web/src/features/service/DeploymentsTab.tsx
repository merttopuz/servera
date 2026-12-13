import * as RT from '@radix-ui/react-tabs'
import { ArrowLeft, Ban, ChevronRight, Container, Ellipsis, ExternalLink, RotateCcw, Rocket, ScrollText, Square, Undo2, X } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { GitHubMark, ServiceIcon } from '@/components/ServiceIcon'
import { GitProviderMark } from '@/components/GitProviderMark'
import { Button } from '@/components/ui/Button'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { CodeBlock } from '@/components/ui/CopyField'
import { EmptyState, ErrorState } from '@/components/ui/EmptyState'
import { IconButton } from '@/components/ui/IconButton'
import { MenuContent, MenuItem, MenuRoot, MenuSeparator, MenuTrigger } from '@/components/ui/Menu'
import { SkeletonRows } from '@/components/ui/Skeleton'
import { TabsContent, TabsRoot } from '@/components/ui/Tabs'
import { errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { absoluteTime, duration, relativeTime } from '@/lib/format'
import { useDeploymentLogs } from '@/lib/logStreams'
import { useCancelDeployment, useDeploy, useDeployments, useRedeploy } from '@/lib/queries'
import { deploymentReason, deploymentStatusInfo, isInProgress } from '@/lib/status'
import { triggerName } from '@/lib/triggers'
import { sourceOf } from '@/lib/deploymentSource'
import type { Deployment, DeploymentStatus, Service } from '@/lib/types'
import { LogViewer, type LogEntry } from './LogViewer'
import type { ServicePanelContext } from './ServicePanel'

// ---- shared pieces --------------------------------------------------------------------------

const pillTone: Record<string, string> = {
  success: 'bg-success-soft text-success',
  warning: 'bg-warning-soft text-warning',
  danger: 'bg-danger-soft text-danger',
  neutral: 'bg-surface-3 text-fg-muted',
  info: 'bg-surface-3 text-fg-muted',
}

/** A deployment's state as a small label: the one place its colour is spent. */
export function StatusPill({ status, className }: { status: DeploymentStatus | string; className?: string }) {
  const info = deploymentStatusInfo(status)
  const label = status === 'active' ? 'Live' : info.label
  return (
    <span
      className={cn(
        'inline-flex h-6 shrink-0 items-center gap-1.5 rounded-[7px] px-2 text-[11px] font-semibold tracking-wide uppercase',
        pillTone[info.tone],
        className,
      )}
    >
      {info.busy && <span className="size-1.5 rounded-full bg-current animate-pulse-dot" aria-hidden />}
      {label}
    </span>
  )
}


/**
 * Where a deployment came from, with no plate behind it: the commit's author with GitHub's mark on
 * their avatar, GitHub's mark alone when the author is not known, or the service's own logo for
 * an image.
 */
function SourceMark({
  d,
  service,
  className,
  small,
}: {
  d: Deployment
  service?: Pick<Service, 'template' | 'icon' | 'kind'>
  className?: string
  /** The timeline's size: an avatar of 24 px, its badge smaller. */
  small?: boolean
}) {
  const src = sourceOf(d)
  const [broken, setBroken] = useState(false)
  if (src.fromRepo) {
    // The author's login is GitHub's: their avatar comes from GitHub only for GitHub's repositories.
    const login = src.provider === 'github' ? d.source.authorLogin : undefined
    if (login && !broken) {
      return (
        <span className={cn('relative inline-flex shrink-0', small ? 'size-6' : 'size-9', className)} title={d.source.authorName || login}>
          <img
            src={`https://github.com/${encodeURIComponent(login)}.png?size=72`}
            alt=""
            draggable={false}
            onError={() => setBroken(true)}
            className={cn('rounded-full object-cover', small ? 'size-6' : 'size-9')}
          />
          <span
            className={cn(
              'absolute flex items-center justify-center rounded-full bg-surface text-fg ring-2 ring-surface',
              small ? '-right-1 -bottom-1 size-[14px]' : '-right-1.5 -bottom-1.5 size-[22px]',
            )}
          >
            <GitHubMark className={small ? 'size-[12px]' : 'size-[20px]'} />
          </span>
        </span>
      )
    }
    return <GitProviderMark provider={src.provider} className={cn('shrink-0 text-fg', small ? 'size-6' : 'size-9', className)} />
  }
  if (service) return <ServiceIcon service={service} source={d.config.source} size={small ? 'sm' : undefined} className={className} />
  return <Container className={cn('shrink-0 text-fg-muted', small ? 'size-5' : 'size-7', className)} />
}

function took(from: string | null | undefined, to: string | null | undefined): string {
  if (!from || !to) return ''
  return duration(new Date(to).getTime() - new Date(from).getTime())
}

type Actions = ReturnType<typeof useDeploymentActions>

function useDeploymentActions(ctx: ServicePanelContext) {
  const deploy = useDeploy(ctx.projectId, ctx.environment.id)
  const redeploy = useRedeploy(ctx.projectId, ctx.environment.id)
  const cancel = useCancelDeployment(ctx.projectId, ctx.environment.id)
  const serviceId = ctx.node.service.id
  return {
    deploy,
    // The newest commit of the branch, or the newest image of the tag: what a push would deploy.
    deployLatest: () => deploy.mutate(serviceId, { onSuccess: () => toast.success(`Deploying the latest ${ctx.node.config.source.type === 'image' ? 'image' : 'commit'}`) }),
    sourceType: ctx.node.config.source.type,
    redeploy: (d: Deployment, rollback: boolean) =>
      redeploy.mutate({ id: d.id, rollback, serviceId }, { onSuccess: () => toast.success(rollback ? 'Rolling back' : 'Redeploying') }),
    cancel: (d: Deployment, onDone?: () => void) =>
      cancel.mutate(
        { id: d.id, serviceId },
        {
          onSuccess: () => {
            toast.success(isInProgress(d.status) ? 'Deployment cancelled' : 'Deployment stopped')
            onDone?.()
          },
        },
      ),
    cancelPending: cancel.isPending,
    redeployPending: redeploy.isPending,
  }
}

/** Redeploy, roll back, cancel, stop: one menu wherever a deployment is shown. */
function DeploymentMenu({ d, isLive, actions, onOpen }: { d: Deployment; isLive: boolean; actions: Actions; onOpen?: () => void }) {
  const [confirmStop, setConfirmStop] = useState(false)
  const openingDialog = useRef(false)
  return (
    <>
      <MenuRoot>
        <MenuTrigger asChild>
          <IconButton label="Deployment actions" tooltip={false}>
            <Ellipsis className="size-4" />
          </IconButton>
        </MenuTrigger>
        <MenuContent
          align="end"
          onCloseAutoFocus={(e) => {
            if (openingDialog.current) e.preventDefault()
            openingDialog.current = false
          }}
        >
          {onOpen && (
            <>
              <MenuItem icon={<ScrollText />} onSelect={onOpen}>
                View Logs
              </MenuItem>
              <MenuSeparator />
            </>
          )}
          {isLive && actions.sourceType && (
            <MenuItem icon={<Rocket />} onSelect={actions.deployLatest}>
              {actions.sourceType === 'image' ? 'Deploy Latest Image' : 'Deploy Latest Commit'}
            </MenuItem>
          )}
          {/* On an older deployment the two differ: its code with today's settings, or both as they were. */}
          {!isInProgress(d.status) && (
            <MenuItem icon={<RotateCcw />} onSelect={() => actions.redeploy(d, false)} hint={isLive ? undefined : "Its code, with today's settings"}>
              Redeploy
            </MenuItem>
          )}
          {!isLive && !isInProgress(d.status) && (
            <MenuItem icon={<Undo2 />} onSelect={() => actions.redeploy(d, true)} hint="Its code and settings, as they were">
              Roll Back to This
            </MenuItem>
          )}
          {isInProgress(d.status) && (
            <MenuItem icon={<Ban />} danger onSelect={() => actions.cancel(d)}>
              Cancel Deployment
            </MenuItem>
          )}
          {(d.status === 'active' || d.status === 'crashed') && (
            <>
              <MenuSeparator />
              <MenuItem
                icon={<Square />}
                danger
                onSelect={() => {
                  openingDialog.current = true
                  setConfirmStop(true)
                }}
              >
                Stop Deployment…
              </MenuItem>
            </>
          )}
        </MenuContent>
      </MenuRoot>
      <ConfirmDialog
        open={confirmStop}
        onOpenChange={setConfirmStop}
        title="Stop this deployment?"
        description="Its containers are removed and the service is offline until the next deploy."
        confirmLabel="Stop Deployment"
        danger
        loading={actions.cancelPending}
        onConfirm={() => actions.cancel(d, () => setConfirmStop(false))}
      />
    </>
  )
}

// ---- list -----------------------------------------------------------------------------------

const DAY = 86_400_000

/** "Today", "Yesterday", or the date, for a deployment's day. */
function dayLabel(iso: string, now: number): string {
  const day = new Date(iso)
  day.setHours(0, 0, 0, 0)
  const today = new Date(now)
  today.setHours(0, 0, 0, 0)
  const diff = Math.round((today.getTime() - day.getTime()) / DAY)
  if (diff === 0) return 'Today'
  if (diff === 1) return 'Yesterday'
  return day.toLocaleDateString('en-GB', { day: 'numeric', month: 'short', ...(day.getFullYear() === today.getFullYear() ? {} : { year: 'numeric' }) })
}

/** Only what is not simply past gets a word: removed is how every older deployment ends. */
const statusWord: Record<string, { text: string; className: string } | undefined> = {
  active: { text: 'Live', className: 'text-success' },
  failed: { text: 'Failed', className: 'text-danger' },
  crashed: { text: 'Crashed', className: 'text-danger' },
  skipped: { text: 'Skipped', className: 'text-fg-muted' },
  cancelled: { text: 'Cancelled', className: 'text-fg-muted' },
  waiting: { text: 'Waiting for CI', className: 'text-fg' },
  queued: { text: 'Queued', className: 'text-fg' },
  building: { text: 'Building', className: 'text-fg' },
  deploying: { text: 'Deploying', className: 'text-fg' },
}

const PAGE = 30

/** The deployments as a timeline: grouped by day, newest first, the exceptions in words. */
export function DeploymentsTab({ ctx, onOpen }: { ctx: ServicePanelContext; onOpen: (id: string) => void }) {
  const { service } = ctx.node
  const list = useDeployments(service.id, ctx.environment.id)
  const actions = useDeploymentActions(ctx)
  const [shown, setShown] = useState(PAGE)
  // "Today" as of when the list loaded (render must stay pure).
  const [now] = useState(() => Date.now())

  if (list.isPending) return <div className="px-7 pt-6"><SkeletonRows rows={5} /></div>
  if (list.isError) return <div className="px-7 pt-6"><ErrorState message={errorMessage(list.error)} onRetry={() => void list.refetch()} /></div>
  if (list.data.length === 0) {
    return (
      <div className="px-7 pt-6">
        <EmptyState
          icon={<Rocket className="size-5" />}
          title="No deployments yet"
          description={ctx.node.config.source.type ? undefined : 'Connect a repository or an image in Settings first.'}
          action={
            ctx.node.config.source.type ? (
              <Button variant="primary" loading={actions.deploy.isPending} onClick={() => actions.deploy.mutate(service.id)}>
                Deploy Now
              </Button>
            ) : undefined
          }
        />
      </div>
    )
  }

  // What runs now and what is on its way lead, apart from the history.
  const live = list.data.find((d) => d.status === 'active')
  const coming = list.data.filter((d) => isInProgress(d.status) || d.status === 'waiting')
  const past = list.data.filter((d) => d !== live && !coming.includes(d))
  const days: Array<{ label: string; items: Deployment[] }> = []
  for (const d of past.slice(0, shown)) {
    const label = dayLabel(d.createdAt, now)
    if (days[days.length - 1]?.label !== label) days.push({ label, items: [] })
    days[days.length - 1].items.push(d)
  }

  return (
    <div className="flex flex-col gap-7 px-7 pt-6 pb-10">
      {(live || coming.length > 0) && (
        <ul className="-mx-2.5 flex flex-col gap-1">
          {coming.map((d) => (
            <TimelineRow key={d.id} d={d} service={service} actions={actions} onOpen={() => onOpen(d.id)} />
          ))}
          {live && <TimelineRow d={live} service={service} actions={actions} onOpen={() => onOpen(live.id)} lead />}
        </ul>
      )}
      {days.map((g) => (
        <section key={g.label} aria-label={g.label}>
          <h3 className="mb-1 text-[12px] font-medium text-fg-subtle">{g.label}</h3>
          <ul className="-mx-2.5">
            {g.items.map((d) => (
              <TimelineRow key={d.id} d={d} service={service} actions={actions} onOpen={() => onOpen(d.id)} />
            ))}
          </ul>
        </section>
      ))}
      {past.length > shown && (
        <button type="button" onClick={() => setShown((n) => n + PAGE)} className="self-start text-[13px] text-fg-muted hover:text-fg">
          Show older
        </button>
      )}
    </div>
  )
}

/** Where a deployment in flight is: the steps it goes through, the current one in full colour. */
function Steps({ d }: { d: Deployment }) {
  const steps = d.status === 'waiting' ? ['Waiting for CI', 'Building', 'Deploying'] : ['Queued', 'Building', 'Deploying']
  const current = d.status === 'deploying' ? 2 : d.status === 'building' ? 1 : 0
  return (
    <span className="mt-1 flex items-center gap-1.5 text-[12px]">
      {steps.map((s, i) => (
        <span key={s} className="inline-flex items-center gap-1.5">
          {i > 0 && <ChevronRight className="size-3 text-fg-subtle" aria-hidden />}
          <span className={i < current ? 'text-fg-muted' : i === current ? 'font-medium text-fg' : 'text-fg-subtle'}>{s}</span>
        </span>
      ))}
    </span>
  )
}

function TimelineRow({
  d,
  service,
  actions,
  onOpen,
  lead,
}: {
  d: Deployment
  service: Pick<Service, 'template' | 'icon' | 'kind'>
  actions: Actions
  onOpen: () => void
  /** The live deployment at the top: a soft green ground, how long it has been live, its logs at hand. */
  lead?: boolean
}) {
  const src = sourceOf(d)
  const reason = deploymentReason(d)
  const word = statusWord[d.status]
  const live = d.status === 'active'
  const busy = isInProgress(d.status) || d.status === 'waiting'
  const past = d.status === 'removed'
  const built = took(d.buildStartedAt, d.buildFinishedAt)
  const started = took(d.startedAt, d.liveAt)
  const meta = [
    lead && `Live for ${relativeTime(d.liveAt ?? d.startedAt ?? d.updatedAt).replace(/ ago$/, '')}`,
    src.sha,
    src.branch,
    d.source.authorName,
    triggerName(d.trigger),
    live && built && `built in ${built}`,
    live && started && `started in ${started}`,
  ].filter(Boolean)
  const dot = live
    ? 'bg-success'
    : d.status === 'failed' || d.status === 'crashed'
      ? 'bg-danger'
      : busy
        ? 'bg-fg animate-pulse-dot'
        : past
          ? 'bg-fg-subtle/40'
          : 'shadow-[inset_0_0_0_1.5px_var(--fg-subtle)]'
  return (
    <li
      className={cn(
        'group flex items-start gap-3 rounded-[10px] px-2.5 py-2 transition-colors',
        lead ? 'bg-success-soft/30 py-3 hover:bg-success-soft/45' : 'hover:bg-surface-2 has-[[data-state=open]]:bg-surface-2',
      )}
    >
      <span className={cn('mt-[7px] size-2 shrink-0 rounded-full', dot, lead && 'shadow-[0_0_0_3px_color-mix(in_oklab,var(--success)_25%,transparent)]')} aria-hidden />
      <SourceMark d={d} service={service} small className={past ? 'opacity-60' : undefined} />
      <button type="button" onClick={onOpen} className="min-w-0 flex-1 text-left">
        <span className="flex items-baseline gap-2">
          <span className={cn('truncate', lead ? 'text-[14.5px] font-medium' : 'text-[13.5px]', past ? 'text-fg-muted' : 'text-fg')}>{src.title}</span>
          {word && !lead && <span className={cn('shrink-0 text-[12px] font-medium', word.className)}>{word.text}</span>}
        </span>
        <span className="block truncate text-[12px] text-fg-subtle">{meta.join(' · ')}</span>
        {reason && <span className={cn('block truncate text-[12px]', reason.danger ? 'text-danger' : 'text-fg-muted')}>{reason.text}</span>}
        {busy && <Steps d={d} />}
      </button>
      <span className="flex h-6 shrink-0 items-center gap-1">
        {!lead && (
          <time dateTime={d.createdAt} title={absoluteTime(d.createdAt)} className="text-[12px] text-fg-subtle tabular-nums group-focus-within:hidden group-hover:hidden group-has-[[data-state=open]]:hidden">
            {new Date(d.createdAt).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })}
          </time>
        )}
        {/* Shown on hover, and while its menu is open, so the menu keeps its anchor; always for the live one. */}
        <span className={cn('items-center gap-1', lead ? 'flex' : 'hidden group-focus-within:flex group-hover:flex group-has-[[data-state=open]]:flex')}>
          <Button size="sm" variant="ghost" onClick={onOpen}>
            {busy || live ? 'View Logs' : 'Details'}
          </Button>
          <DeploymentMenu d={d} isLive={live} actions={actions} />
        </span>
      </span>
    </li>
  )
}

// ---- one deployment -----------------------------------------------------------------------

type SheetTab = 'details' | 'build' | 'deploy'

function defaultTab(d: Deployment | null): SheetTab {
  if (!d) return 'details'
  if (d.status === 'queued' || d.status === 'building') return 'build'
  if (d.status === 'deploying' || d.status === 'crashed') return 'deploy'
  if (d.status === 'failed') return d.buildStartedAt && !d.buildFinishedAt ? 'build' : 'deploy'
  return 'details'
}

/**
 * One deployment, as a sheet over the service (it slides in and leaves the service's edge in view,
 * so the way back is obvious): what it is and how it went, its build and its deploy output.
 */
export function DeploymentSheet({
  ctx,
  deploymentId,
  onClose,
}: {
  ctx: ServicePanelContext
  deploymentId: string
  onClose: () => void
}) {
  const list = useDeployments(ctx.node.service.id, ctx.environment.id)
  const initial = list.data?.find((d) => d.id === deploymentId) ?? null
  const { lines, deployment: live, state } = useDeploymentLogs(deploymentId)
  const d = live ?? initial
  const isLive = d?.status === 'active'
  const actions = useDeploymentActions(ctx)
  const [tab, setTab] = useState<SheetTab | null>(null)
  const current = tab ?? defaultTab(d)
  const src = d ? sourceOf(d) : null

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || document.querySelector('[role="alertdialog"],[data-radix-popper-content-wrapper]')) return
      e.stopImmediatePropagation()
      onClose()
    }
    window.addEventListener('keydown', onKey, { capture: true })
    return () => window.removeEventListener('keydown', onKey, { capture: true })
  }, [onClose])

  const buildFinishedAt = d?.buildFinishedAt
  const buildStartedAt = d?.buildStartedAt
  const { build, deploy } = useMemo(() => {
    const cut = buildFinishedAt ? new Date(buildFinishedAt).getTime() : Infinity
    const build: LogEntry[] = []
    const deploy: LogEntry[] = []
    for (const l of lines) {
      const entry: LogEntry = { key: String(l.seq), ts: l.ts, stream: l.stream, text: l.line }
      const isBuild = l.stream === 'build' || (l.stream === 'system' && new Date(l.ts).getTime() <= cut && !!buildStartedAt)
      ;(isBuild ? build : deploy).push(entry)
    }
    return { build, deploy }
  }, [lines, buildFinishedAt, buildStartedAt])

  const streamText =
    state === 'live' && d && isInProgress(d.status)
      ? 'Streaming live'
      : state === 'reconnecting'
        ? 'Reconnecting…'
        : state === 'error'
          ? 'The log stream is unavailable.'
          : state === 'connecting'
            ? 'Connecting…'
            : ''

  return (
    <>
      <div className="absolute inset-0 z-20 bg-black/25 animate-fade-in" onClick={onClose} aria-hidden />
      <section
        role="dialog"
        aria-label="Deployment"
        className="absolute inset-y-0 right-0 left-6 z-30 flex flex-col overflow-hidden rounded-[22px] bg-surface shadow-[-24px_0_60px_-24px_rgb(0_0_0/0.55),0_0_0_0.5px_var(--border-strong)] animate-slide-in"
      >
        <header className="flex items-center gap-3 px-6 pt-5 pb-4">
          <IconButton label="Back to deployments" onClick={onClose}>
            <ArrowLeft className="size-4" />
          </IconButton>
          <div className="min-w-0 flex-1">
            <div className="flex min-w-0 items-center gap-2.5">
              <h2 className="truncate text-[18px] font-bold tracking-tight">
                {ctx.node.service.name}
                {src?.sha && <span className="ml-2 font-mono text-[15px] font-medium text-fg-muted">{src.sha}</span>}
              </h2>
              {d && <StatusPill status={d.status} />}
            </div>
            {d && (
              <p className="mt-0.5 text-[12.5px] text-fg-muted" title={absoluteTime(d.createdAt)}>
                {absoluteTime(d.createdAt)} · {triggerName(d.trigger)}
              </p>
            )}
          </div>
          {d && <DeploymentMenu d={d} isLive={isLive} actions={actions} />}
          <button
            type="button"
            aria-label="Close"
            onClick={onClose}
            className="inline-flex size-7 shrink-0 items-center justify-center rounded-full bg-surface-2 text-fg-muted transition-colors hover:bg-surface-3 hover:text-fg"
          >
            <X className="size-3.5" />
          </button>
        </header>

        <TabsRoot value={current} onValueChange={(v) => setTab(v as SheetTab)} className="flex min-h-0 flex-1 flex-col">
          <RT.List aria-label="Deployment sections" className="flex items-end gap-6 border-b border-border px-7">
            {(
              [
                ['details', 'Details'],
                ...(d?.buildStartedAt || build.length ? ([['build', 'Build Logs']] as const) : []),
                ['deploy', 'Deploy Logs'],
              ] as Array<[SheetTab, string]>
            ).map(([id, label]) => (
              <RT.Trigger
                key={id}
                value={id}
                className="relative flex h-11 items-center text-[14px] font-medium text-fg-muted transition-colors after:absolute after:inset-x-0 after:-bottom-px after:h-[2px] after:rounded-full hover:text-fg data-[state=active]:text-fg data-[state=active]:after:bg-fg"
              >
                {label}
              </RT.Trigger>
            ))}
          </RT.List>
          <div className="min-h-0 flex-1 overflow-hidden">
            <TabsContent value="details" className="h-full overflow-y-auto focus:outline-none">
              {d ? <DeploymentDetails d={d} service={ctx.node.service} onLogs={() => setTab(defaultTab(d) === 'details' ? 'deploy' : defaultTab(d))} /> : <div className="p-7"><SkeletonRows rows={4} /></div>}
            </TabsContent>
            <TabsContent value="build" className="flex h-full flex-col px-7 pt-5 pb-5 focus:outline-none">
              <LogViewer
                filename={`${ctx.node.service.name}-${src?.sha || 'deployment'}-build.txt`}
                lines={build}
                emptyText={state === 'ended' ? 'No build output.' : 'Waiting for the build…'}
                status={<LogStatus text={streamText} count={build.length} took={took(d?.buildStartedAt, d?.buildFinishedAt)} />}
              />
            </TabsContent>
            <TabsContent value="deploy" className="flex h-full flex-col px-7 pt-5 pb-5 focus:outline-none">
              <LogViewer
                filename={`${ctx.node.service.name}-${src?.sha || 'deployment'}-deploy.txt`}
                lines={deploy}
                emptyText={state === 'ended' ? 'No deploy output.' : 'Waiting for the deploy…'}
                status={<LogStatus text={streamText} count={deploy.length} />}
              />
            </TabsContent>
          </div>
        </TabsRoot>
      </section>
    </>
  )
}

function LogStatus({ text, count, took }: { text: string; count: number; took?: string }) {
  return (
    <>
      <span className="flex items-center gap-2">
        {text === 'Streaming live' && <span className="size-1.5 rounded-full bg-success animate-pulse-dot" aria-hidden />}
        {text}
      </span>
      <span>
        {count} {count === 1 ? 'line' : 'lines'}
        {took ? ` · took ${took}` : ''}
      </span>
    </>
  )
}

const builderName: Record<string, string> = { railpack: 'Railpack', dockerfile: 'Dockerfile', static: 'Static', '': 'Automatic' }
const restartName: Record<string, string> = { 'on-failure': 'On failure', always: 'Always', never: 'Never', '': 'On failure' }

function DeploymentDetails({ d, service, onLogs }: { d: Deployment; service: Pick<Service, 'template' | 'icon' | 'kind'>; onLogs: () => void }) {
  const [code, setCode] = useState(false)
  const src = sourceOf(d)
  const info = deploymentStatusInfo(d.status)
  const c = d.config
  const ended = d.finishedAt ?? (d.status === 'active' ? null : d.updatedAt)

  const steps: Array<{ label: string; at: string | null; took?: string; note?: string; state: 'done' | 'now' | 'failed' | 'skipped' }> = [
    { label: 'Queued', at: d.createdAt, state: 'done' },
    ...(d.buildStartedAt || d.status === 'building'
      ? [
          {
            label: 'Build',
            at: d.buildStartedAt,
            took: took(d.buildStartedAt, d.buildFinishedAt),
            state: d.status === 'building' ? ('now' as const) : d.buildFinishedAt ? ('done' as const) : ('failed' as const),
          },
        ]
      : []),
    {
      label: 'Deploy',
      at: d.startedAt,
      took: took(d.startedAt, d.liveAt),
      state:
        d.status === 'deploying'
          ? 'now'
          : d.liveAt || (d.startedAt && (d.status === 'active' || d.status === 'removed'))
            ? 'done'
            : d.startedAt && (d.status === 'failed' || d.status === 'crashed')
              ? 'failed'
              : d.status === 'failed' && !d.buildStartedAt
                ? 'failed'
                : 'skipped',
    },
    // Live: recorded since migration 18; older deployments that went live show it without a time.
    ...(d.liveAt || (d.startedAt && (d.status === 'active' || d.status === 'removed'))
      ? [{ label: 'Live', at: d.liveAt, state: 'done' as const, note: d.liveAt ? undefined : 'Time not recorded' }]
      : []),
    ...(ended && d.status !== 'failed' && d.status !== 'active' && !isInProgress(d.status)
      ? [{ label: info.label, at: ended, state: d.status === 'crashed' ? ('failed' as const) : ('done' as const) }]
      : []),
  ]

  const build: Array<[string, ReactNode]> = [
    ['Builder', builderName[c.build.builder ?? ''] ?? c.build.builder],
    ...(c.build.dockerfilePath ? [['Dockerfile', <Mono key="df">{c.build.dockerfilePath}</Mono>] as [string, ReactNode]] : []),
    ...(c.build.builder === 'static' ? [['Serves', c.build.staticDir ? <Mono key="sd">{c.build.staticDir}</Mono> : 'public, or the root directory'] as [string, ReactNode]] : []),
    ...(c.build.buildCommand ? [['Build command', <Mono key="bc">{c.build.buildCommand}</Mono>] as [string, ReactNode]] : []),
    ...(c.source.rootDir ? [['Root directory', <Mono key="rd">{c.source.rootDir}</Mono>] as [string, ReactNode]] : []),
    ...(c.source.watchPaths?.length
      ? [['Watch paths', <span key="wp" className="flex flex-col items-end gap-0.5">{c.source.watchPaths.map((p) => <Mono key={p}>{p}</Mono>)}</span>] as [string, ReactNode]]
      : []),
  ]
  const deploy: Array<[string, ReactNode]> = [
    ...(c.deploy.startCommand ? [['Start command', <Mono key="sc">{c.deploy.startCommand}</Mono>] as [string, ReactNode]] : []),
    ...(c.deploy.preDeployCommand ? [['Pre-deploy', <Mono key="pd">{c.deploy.preDeployCommand}</Mono>] as [string, ReactNode]] : []),
    ...(c.deploy.healthcheckPath
      ? [['Healthcheck', <span key="hc"><Mono>{c.deploy.healthcheckPath}</Mono>{c.deploy.healthcheckTimeout ? ` · ${c.deploy.healthcheckTimeout} s` : ''}</span>] as [string, ReactNode]]
      : []),
    ['Restart', `${restartName[c.deploy.restartPolicy ?? ''] ?? c.deploy.restartPolicy}${c.deploy.maxRestarts != null && (c.deploy.restartPolicy ?? 'on-failure') === 'on-failure' ? ` · up to ${c.deploy.maxRestarts}` : ''}`],
    ['Replicas', String(c.deploy.replicas ?? 1)],
    ...(c.deploy.cronSchedule ? [['Schedule', <Mono key="cr">{c.deploy.cronSchedule}</Mono>] as [string, ReactNode]] : []),
    ...(c.deploy.resources?.cpus ? [['CPU limit', `${c.deploy.resources.cpus} vCPU`] as [string, ReactNode]] : []),
    ...(c.deploy.resources?.memoryMB ? [['Memory limit', `${c.deploy.resources.memoryMB} MB`] as [string, ReactNode]] : []),
    ...(c.networking.port ? [['Port', String(c.networking.port)] as [string, ReactNode]] : []),
  ]

  const banner =
    d.status === 'active'
      ? { tone: 'bg-success-soft/60 text-success', text: 'Deployment successful' }
      : d.status === 'failed' || d.status === 'crashed'
        ? { tone: 'bg-danger-soft text-danger', text: d.statusDetail || `${info.label} without a message` }
        : isInProgress(d.status)
          ? { tone: 'bg-warning-soft/60 text-warning', text: `${info.label}…` }
          : { tone: 'bg-surface-2 text-fg-muted', text: d.statusDetail || info.label }

  return (
    <div className="flex flex-col gap-7 px-7 pt-6 pb-10">
      <div className={cn('flex items-center gap-3 rounded-[14px] px-4 py-3 text-[13.5px] font-medium', banner.tone)}>
        <span className="min-w-0 flex-1">{banner.text}</span>
        {(d.status === 'failed' || d.status === 'crashed' || isInProgress(d.status)) && (
          <Button size="sm" variant="ghost" icon={<ScrollText className="size-3.5" />} onClick={onLogs}>
            View Logs
          </Button>
        )}
      </div>

      <section>
        <h3 className="mb-2.5 px-1 text-[13px] font-semibold text-fg-muted">Source</h3>
        <div className="flex items-start gap-3.5 rounded-[16px] bg-surface-2/50 px-5 py-4">
          <SourceMark d={d} service={service} className="mt-0.5" />
          <div className="min-w-0 flex-1">
            <p className="text-[14px] leading-snug font-medium break-words">{d.source.message?.split('\n')[0] || src.title}</p>
            <p className="mt-1 flex flex-wrap items-center gap-x-1.5 text-[12.5px] text-fg-muted">
              {src.repo && <span>{src.repo}</span>}
              {src.branch && <span>· {src.branch}</span>}
              {src.image && <Mono>{src.image}</Mono>}
              {src.commitUrl && (
                <a href={src.commitUrl} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 font-mono text-fg hover:underline">
                  · {src.sha}
                  <ExternalLink className="size-3 text-fg-subtle" />
                </a>
              )}
            </p>
          </div>
        </div>
      </section>

      <section>
        <h3 className="mb-2.5 px-1 text-[13px] font-semibold text-fg-muted">Timeline</h3>
        <ol className="rounded-[16px] bg-surface-2/50 px-5 py-2">
          {steps.map((s, i) => (
            <li key={s.label + i} className="relative flex items-center gap-3.5 py-2.5 text-[13.5px]">
              {i < steps.length - 1 && <span aria-hidden className="absolute top-[calc(50%+7px)] left-[4.5px] h-[calc(100%-6px)] w-px bg-border-strong" />}
              <span
                aria-hidden
                className={cn(
                  'relative size-2.5 shrink-0 rounded-full',
                  s.state === 'done' && 'bg-fg-muted',
                  s.state === 'now' && 'bg-warning animate-pulse-dot',
                  s.state === 'failed' && 'bg-danger',
                  s.state === 'skipped' && 'shadow-[inset_0_0_0_1.5px_var(--border-strong)]',
                )}
              />
              <span className={cn('w-20 font-medium', s.state === 'skipped' && 'text-fg-subtle', s.state === 'failed' && 'text-danger')}>{s.label}</span>
              <span className="flex-1 text-fg-muted">{s.at ? absoluteTime(s.at) : s.state === 'skipped' ? 'Did not run' : (s.note ?? '')}</span>
              {s.took && <span className="text-fg-muted tabular-nums">{s.took}</span>}
            </li>
          ))}
        </ol>
      </section>

      <section>
        <div className="mb-2.5 flex items-center justify-between px-1">
          <h3 className="text-[13px] font-semibold text-fg-muted">Configuration</h3>
          <div className="flex h-7 items-center rounded-[9px] bg-surface-2 p-0.5 text-[12px] font-medium">
            {[
              [false, 'Summary'],
              [true, 'JSON'],
            ].map(([v, label]) => (
              <button
                key={String(v)}
                type="button"
                aria-pressed={code === v}
                onClick={() => setCode(v as boolean)}
                className={cn('h-6 rounded-[7px] px-2.5 transition-colors', code === v ? 'bg-surface-3 text-fg' : 'text-fg-muted hover:text-fg')}
              >
                {label as string}
              </button>
            ))}
          </div>
        </div>
        {code ? (
          <CodeBlock title="Configuration" code={JSON.stringify(c, null, 2)} />
        ) : (
          <div className="grid grid-cols-2 gap-3">
            <ConfigCard title="Build" rows={d.buildStartedAt || c.source.repo ? build : [['Image', <Mono key="im">{src.image || d.image}</Mono>]]} />
            <ConfigCard title="Deploy" rows={deploy} />
          </div>
        )}
      </section>
    </div>
  )
}

function Mono({ children }: { children: ReactNode }) {
  return <span className="font-mono text-[12.5px] break-all">{children}</span>
}

function ConfigCard({ title, rows }: { title: string; rows: Array<[string, ReactNode]> }) {
  return (
    <div className="rounded-[16px] bg-surface-2/50 px-4 py-3">
      <h4 className="mb-1 text-[13px] font-semibold">{title}</h4>
      <dl className="divide-y divide-border text-[13px]">
        {rows.map(([k, v]) => (
          <div key={k} className="flex items-start justify-between gap-3 py-2">
            <dt className="shrink-0 text-fg-muted">{k}</dt>
            <dd className="min-w-0 text-right">{v}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}
