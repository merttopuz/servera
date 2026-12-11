import * as RT from '@radix-ui/react-tabs'
import { ArrowLeft, Ban, ChevronRight, Container, Ellipsis, ExternalLink, Globe, RotateCcw, Rocket, ScrollText, Server, Square, Undo2, X } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { GitHubMark, ServiceIcon } from '@/components/ServiceIcon'
import { repoLabel, repoProvider } from '@/lib/github'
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
import { deploymentNodeNames } from '@/lib/replicas'
import { absoluteTime, duration, relativeTime, shortSha } from '@/lib/format'
import { useDeploymentLogs } from '@/lib/logStreams'
import { useCancelDeployment, useDeploy, useDeployments, useNodes, useRedeploy } from '@/lib/queries'
import { deploymentReason, deploymentStatusInfo, isInProgress } from '@/lib/status'
import { triggerName } from '@/lib/triggers'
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

function sourceOf(d: Deployment) {
  const repo = d.source.repo || d.config.source.repo
  const image = d.source.image || d.image || d.config.source.image
  const title = d.source.message?.split('\n')[0] || (d.source.commit ? `Commit ${shortSha(d.source.commit)}` : image || repo || 'Deployment')
  const github = repo && /github\.com|^[\w.-]+\/[\w.-]+$/.test(repo) ? repo.replace(/^https:\/\/github\.com\//, '').replace(/\.git$/, '') : ''
  const provider = repoProvider(repo)
  // The commit's page on its server, where the address says which kind it is (ADR 0044).
  const web = !github && repo ? repo.replace(/\.git$/, '') : ''
  const otherCommit = provider === 'gitlab' ? `${web}/-/commit/` : provider === 'gitea' || provider === 'forgejo' ? `${web}/commit/` : ''
  return {
    title,
    provider,
    repo: github || repoLabel(repo),
    branch: d.source.branch || d.config.source.branch || '',
    sha: d.source.commit ? shortSha(d.source.commit) : '',
    commitUrl: !d.source.commit ? '' : github ? `https://github.com/${github}/commit/${d.source.commit}` : otherCommit ? otherCommit + d.source.commit : '',
    image: !d.source.commit ? image : '',
    fromRepo: !!(d.source.commit || repo),
  }
}

/**
 * Where a deployment came from, with no plate behind it: the commit's author with GitHub's mark on
 * their avatar, GitHub's mark alone when the author is not known, or the service's own logo for
 * an image.
 */
function SourceMark({ d, service, className }: { d: Deployment; service?: Pick<Service, 'template' | 'icon' | 'kind'>; className?: string }) {
  const src = sourceOf(d)
  const [broken, setBroken] = useState(false)
  if (src.fromRepo) {
    // The author's login is GitHub's: their avatar comes from GitHub only for GitHub's repositories.
    const login = src.provider === 'github' ? d.source.authorLogin : undefined
    if (login && !broken) {
      return (
        <span className={cn('relative inline-flex size-9 shrink-0', className)} title={d.source.authorName || login}>
          <img
            src={`https://github.com/${encodeURIComponent(login)}.png?size=72`}
            alt=""
            draggable={false}
            onError={() => setBroken(true)}
            className="size-9 rounded-full object-cover"
          />
          <span className="absolute -right-1.5 -bottom-1.5 flex size-[22px] items-center justify-center rounded-full bg-surface text-fg ring-2 ring-surface">
            <GitHubMark className="size-[20px]" />
          </span>
        </span>
      )
    }
    return <GitProviderMark provider={src.provider} className={cn('size-9 shrink-0 text-fg', className)} />
  }
  if (service) return <ServiceIcon service={service} source={d.config.source} className={className} />
  return <Container className={cn('size-7 shrink-0 text-fg-muted', className)} />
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
          {!isInProgress(d.status) && (
            <MenuItem icon={<RotateCcw />} onSelect={() => actions.redeploy(d, false)}>
              Redeploy
            </MenuItem>
          )}
          {!isLive && !isInProgress(d.status) && (
            <MenuItem icon={<Undo2 />} onSelect={() => actions.redeploy(d, true)}>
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

/** The live deployment leads in its own card; work in flight above it; history below, quieter. */
export function DeploymentsTab({ ctx, onOpen }: { ctx: ServicePanelContext; onOpen: (id: string) => void }) {
  const { service, domains, replicas, deployment } = ctx.node
  const list = useDeployments(service.id, ctx.environment.id)
  const nodes = useNodes(30_000)
  const actions = useDeploymentActions(ctx)
  const [hideRemoved, setHideRemoved] = useState(false)
  const node = nodes.data?.find((n) => n.id === deployment?.nodeId)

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

  const live = list.data.find((d) => d.status === 'active')
  const inFlight = list.data.filter((d) => isInProgress(d.status))
  const history = list.data.filter((d) => d !== live && !inFlight.includes(d))
  const shownHistory = hideRemoved ? history.filter((d) => d.status !== 'removed' && d.status !== 'cancelled') : history
  const domain = domains[0]

  return (
    <div className="flex flex-col gap-4 px-7 pt-5 pb-10">
      {(domain || node) && (
        <div className="flex items-center gap-4 px-1 text-[13px] text-fg-muted">
          {domain && (
            <a
              href={`${domain.hostname.endsWith('.localhost') ? 'http' : 'https'}://${domain.hostname}`}
              target="_blank"
              rel="noreferrer noopener"
              className="inline-flex min-w-0 items-center gap-1.5 text-fg hover:underline"
            >
              <Globe className={cn('size-3.5 shrink-0', live ? 'text-success' : 'text-fg-subtle')} />
              <span className="truncate">{domain.hostname}</span>
            </a>
          )}
          <span className="ml-auto flex shrink-0 items-center gap-3">
            {node && (
              <span className="inline-flex items-center gap-1.5">
                <Server className="size-3.5" />
                {deploymentNodeNames(deployment, nodes.data).join(', ') || node.name}
              </span>
            )}
            {replicas && replicas.length > 0 && (
              <span>
                {replicas.length} {replicas.length === 1 ? 'replica' : 'replicas'}
              </span>
            )}
          </span>
        </div>
      )}

      {inFlight.map((d) => (
        <DeploymentCard key={d.id} d={d} service={service} isLive={false} actions={actions} onOpen={() => onOpen(d.id)} />
      ))}
      {live && <DeploymentCard d={live} service={service} isLive actions={actions} onOpen={() => onOpen(live.id)} />}

      {history.length > 0 && (
        <section className="mt-4">
          <div className="mb-2.5 flex items-center justify-between px-1">
            <h3 className="text-[13px] font-semibold text-fg-muted">History</h3>
            {history.some((d) => d.status === 'removed' || d.status === 'cancelled') && (
              <button
                type="button"
                onClick={() => setHideRemoved((h) => !h)}
                className="text-[12.5px] font-medium text-fg-muted hover:text-fg"
              >
                {hideRemoved ? 'Show All' : 'Hide Removed'}
              </button>
            )}
          </div>
          <ul className="flex flex-col gap-2.5">
            {shownHistory.map((d) => (
              <HistoryRow key={d.id} d={d} service={service} actions={actions} onOpen={() => onOpen(d.id)} />
            ))}
            {shownHistory.length === 0 && (
              <li className="rounded-[16px] bg-surface-2/50 px-5 py-6 text-center text-[13px] text-fg-muted">Only removed deployments</li>
            )}
          </ul>
        </section>
      )}
    </div>
  )
}

function Meta({ d }: { d: Deployment }) {
  const src = sourceOf(d)
  return (
    <p className="mt-1 flex min-w-0 flex-wrap items-center gap-x-1.5 text-[12.5px] text-fg-muted">
      {src.sha && <span className="font-mono text-[12px]">{src.sha}</span>}
      {src.sha && src.branch && <span aria-hidden>·</span>}
      {src.branch && <span>{src.branch}</span>}
      {(src.sha || src.branch) && <span aria-hidden>·</span>}
      {d.source.authorName && (
        <>
          <span className="text-fg">{d.source.authorName}</span>
          <span aria-hidden>·</span>
        </>
      )}
      <time dateTime={d.createdAt} title={absoluteTime(d.createdAt)}>
        {relativeTime(d.createdAt)}
      </time>
      <span>{triggerName(d.trigger)}</span>
    </p>
  )
}

function DeploymentCard({
  d,
  service,
  isLive,
  actions,
  onOpen,
}: {
  d: Deployment
  service: Pick<Service, 'template' | 'icon' | 'kind'>
  isLive: boolean
  actions: Actions
  onOpen: () => void
}) {
  const src = sourceOf(d)
  const reason = deploymentReason(d)
  const footer = isLive
    ? [`Live for ${relativeTime(d.liveAt ?? d.startedAt ?? d.updatedAt).replace(/ ago$/, '')}`, took(d.buildStartedAt, d.buildFinishedAt) && `built in ${took(d.buildStartedAt, d.buildFinishedAt)}`, took(d.startedAt, d.liveAt) && `started in ${took(d.startedAt, d.liveAt)}`].filter(Boolean).join(' · ')
    : isInProgress(d.status)
      ? d.status === 'building'
        ? `Building for ${took(d.buildStartedAt ?? d.createdAt, new Date().toISOString())}`
        : d.status === 'deploying'
          ? 'Starting and waiting for the healthcheck'
          : 'Waiting for a builder'
      : ''
  return (
    <article
      className={cn(
        'overflow-hidden rounded-[18px] shadow-[inset_0_0_0_1px_var(--border)]',
        isLive ? 'bg-success-soft/25 shadow-[inset_0_0_0_1px_color-mix(in_oklab,var(--success)_30%,transparent)]' : 'bg-surface-2/50',
      )}
    >
      <div className="flex items-center gap-3.5 px-5 py-4">
        <StatusPill status={d.status} className="w-[84px] justify-center" />
        <SourceMark d={d} service={service} />
        <button type="button" onClick={onOpen} className="min-w-0 flex-1 text-left">
          <p className="truncate text-[15px] font-medium">{src.title}</p>
          <Meta d={d} />
        </button>
        {/* A hairline, no fill of its own: it sits on the card's colour. */}
        <Button
          size="sm"
          variant="outline"
          onClick={onOpen}
          className={cn(
            'bg-transparent',
            isLive && 'shadow-[inset_0_0_0_1px_color-mix(in_oklab,var(--success)_35%,transparent)] hover:bg-success-soft/40',
          )}
        >
          View Logs
        </Button>
        <DeploymentMenu d={d} isLive={isLive} actions={actions} />
      </div>
      {(footer || reason) && (
        <div className={cn('border-t px-5 py-2.5 text-[12.5px]', isLive ? 'border-success/15 text-success' : 'border-border text-fg-muted')}>
          {reason ? <span className={reason.danger ? 'text-danger' : 'text-fg-muted'}>{reason.text}</span> : footer}
        </div>
      )}
    </article>
  )
}

/** A deployment as one card that opens it: what the Overview lists as recent. */
export function DeploymentSummary({ d, service, onOpen }: { d: Deployment; service: Pick<Service, 'template' | 'icon' | 'kind'>; onOpen: () => void }) {
  const src = sourceOf(d)
  const reason = deploymentReason(d)
  return (
    <button
      type="button"
      onClick={onOpen}
      className={cn(
        'group flex w-full items-center gap-3.5 rounded-[16px] px-5 py-3.5 text-left transition-colors',
        d.status === 'active'
          ? 'bg-success-soft/25 shadow-[inset_0_0_0_1px_color-mix(in_oklab,var(--success)_30%,transparent)] hover:bg-success-soft/40'
          : 'bg-surface-2/70 shadow-[inset_0_0_0_1px_var(--border)] hover:bg-surface-2 hover:shadow-[inset_0_0_0_1px_var(--border-strong)]',
      )}
    >
      <StatusPill status={d.status} className="w-[84px] justify-center" />
      <SourceMark d={d} service={service} />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[14.5px] font-medium">{src.title}</span>
        <Meta d={d} />
        {reason && <span className={cn('mt-0.5 block truncate text-[12.5px]', reason.danger ? 'text-danger' : 'text-fg-muted')}>{reason.text}</span>}
      </span>
      <ChevronRight className="size-4 shrink-0 text-fg-subtle transition-transform group-hover:translate-x-0.5" />
    </button>
  )
}

function HistoryRow({
  d,
  service,
  actions,
  onOpen,
}: {
  d: Deployment
  service: Pick<Service, 'template' | 'icon' | 'kind'>
  actions: Actions
  onOpen: () => void
}) {
  const src = sourceOf(d)
  const reason = deploymentReason(d)
  // Each deployment a card of its own, on a hairline: one is told from the next at a glance.
  return (
    <li className="group flex items-center gap-3.5 rounded-[16px] bg-surface-2/70 px-5 py-3.5 shadow-[inset_0_0_0_1px_var(--border)] transition-colors hover:bg-surface-2 hover:shadow-[inset_0_0_0_1px_var(--border-strong)]">
      <StatusPill status={d.status} className="w-[84px] justify-center" />
      <SourceMark d={d} service={service} />
      <button type="button" onClick={onOpen} className="min-w-0 flex-1 text-left">
        <p className="truncate text-[14.5px] font-medium">{src.title}</p>
        <Meta d={d} />
        {reason && <p className={cn('mt-0.5 truncate text-[12.5px]', reason.danger ? 'text-danger' : 'text-fg-muted')}>{reason.text}</p>}
      </button>
      <span className="opacity-60 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
        <DeploymentMenu d={d} isLive={false} actions={actions} onOpen={onOpen} />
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

const builderName: Record<string, string> = { railpack: 'Railpack', dockerfile: 'Dockerfile', '': 'Automatic' }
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
