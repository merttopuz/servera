import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowRightLeft, Check, ChevronDown, ExternalLink, Flag, Undo2, X } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { StatusDot } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { IconButton } from '@/components/ui/IconButton'
import { Field, Input } from '@/components/ui/Input'
import { api, errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { domainState } from '@/lib/domainState'
import { pluralize, relativeTime } from '@/lib/format'
import { keys, useIsAdmin, useMigration } from '@/lib/queries'
import { serviceStatusInfo, toneText, type Tone } from '@/lib/status'
import type { CanvasService, Cutover, Environment, Migration, MigrationEnv, UUID } from '@/lib/types'
import { copiedDatabases, copySummary } from './migration'
import { CutoverDialog } from './CutoverDialog'

type StepState = 'done' | 'current' | 'running' | 'failed' | 'pending'

/**
 * "Moving from Railway" (experience.md, "Moving from Railway"): the steps of the move for the
 * environment in view, each read from the real state, from the import to removing the project on
 * Railway. It stays until the move is finished; it folds into a pill.
 */
export function MigrationPanel({
  projectId,
  environment,
  services,
  onSelect,
}: {
  projectId: UUID
  environment: Environment
  services: CanvasService[]
  onSelect: (serviceId: UUID) => void
}) {
  const migration = useMigration(projectId)
  const m = migration.data
  const env = m?.environments.find((e) => e.environmentId === environment.id)
  const storageKey = `servera.migration.${projectId}.folded`
  const [folded, setFolded] = useState(() => localStorage.getItem(storageKey) === '1')
  if (!m || m.finishedAt || !env) return null

  const steps = migrationSteps(env, services)
  const done = steps.filter((s) => s.state === 'done').length
  const fold = (on: boolean) => {
    setFolded(on)
    localStorage.setItem(storageKey, on ? '1' : '0')
  }

  if (folded) {
    return (
      <button
        type="button"
        onClick={() => fold(false)}
        className="pointer-events-auto flex items-center gap-2.5 rounded-[14px] bg-material py-2 pr-3 pl-3.5 text-[13px] shadow-pop backdrop-blur-xl backdrop-saturate-150 animate-rise hover:bg-surface"
        aria-expanded={false}
      >
        <ArrowRightLeft className="size-3.5 text-fg-muted" aria-hidden />
        <span className="font-semibold">Moving from Railway</span>
        <span className="text-fg-muted tabular-nums">
          {done} of {steps.length}
        </span>
        <ChevronDown className="size-3.5 text-fg-subtle" aria-hidden />
      </button>
    )
  }

  return (
    <section
      aria-label="Moving from Railway"
      className="pointer-events-auto flex max-h-[calc(100vh-9rem)] w-[380px] flex-col overflow-hidden rounded-[18px] bg-material shadow-pop backdrop-blur-xl backdrop-saturate-150 animate-rise"
    >
      <header className="flex items-start gap-3 px-5 pt-4 pb-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold tracking-tight">Moving from Railway</h2>
          <p className="mt-0.5 truncate text-[12.5px] text-fg-muted">
            {m.railwayProjectName} · {env.name} · {done} of {steps.length} done
          </p>
        </div>
        <IconButton size="sm" label="Fold" onClick={() => fold(true)}>
          <ChevronDown className="size-4 rotate-180" />
        </IconButton>
      </header>
      <ol className="flex flex-col overflow-y-auto px-3 pb-3">
        {steps.map((s, i) => (
          <StepRow key={s.id} step={s} last={i === steps.length - 1}>
            {s.id === 'data' && <DataStep projectId={projectId} m={m} env={env} onSelect={onSelect} />}
            {s.id === 'services' && <ServicesStep env={env} services={services} onSelect={onSelect} />}
            {s.id === 'switch' && <SwitchStep projectId={projectId} m={m} env={env} environment={environment} services={services} />}
            {s.id === 'finish' && s.state !== 'pending' && <FinishStep projectId={projectId} m={m} />}
          </StepRow>
        ))}
      </ol>
    </section>
  )
}

interface Step {
  id: 'imported' | 'data' | 'services' | 'switch' | 'finish'
  title: string
  detail?: string
  state: StepState
}

function migrationSteps(env: MigrationEnv, services: CanvasService[]): Step[] {
  const dbs = copiedDatabases(env)
  const steps: Step[] = [
    {
      id: 'imported',
      title: 'Services and settings',
      detail: `${pluralize(env.services.length, 'service')} with their variables, domains and volumes.`,
      state: 'done',
    },
  ]
  if (dbs.length > 0) {
    const copies = dbs.map((d) => env.copies.find((c) => c.serviceId === d.serviceId))
    const summaries = dbs.map((d, i) => copySummary(copies[i], d.engine))
    steps.push({
      id: 'data',
      title: 'Copy the data',
      state: copies.some((c) => c?.state === 'running')
        ? 'running'
        : copies.some((c) => c?.state === 'failed')
          ? 'failed'
          : summaries.every((s) => s.tone === 'success')
            ? 'done'
            : 'current',
    })
  }
  const ours = services.filter((s) => env.services.some((x) => x.serviceId === s.service.id))
  const status = ours.map((s) => serviceStatusInfo(s.deployment))
  steps.push({
    id: 'services',
    title: 'Check the services',
    state: status.some((s) => s.tone === 'danger')
      ? 'failed'
      : status.some((s) => s.busy)
        ? 'running'
        : status.length > 0 && status.every((s) => s.tone === 'success')
          ? 'done'
          : 'current',
  })
  const co = env.cutover
  steps.push({
    id: 'switch',
    title: 'Switch traffic',
    state:
      co?.state === 'switched'
        ? 'done'
        : co?.state === 'running' || co?.state === 'moving-back'
          ? 'running'
          : co?.state === 'failed'
            ? 'failed'
            : 'current',
  })
  steps.push({ id: 'finish', title: 'Remove the project on Railway', state: co?.state === 'switched' ? 'current' : 'pending' })
  // Only the first step not done is "current"; later ones wait.
  let seen = false
  for (const s of steps) {
    if (s.state === 'done') continue
    if (seen && s.state === 'current') s.state = 'pending'
    seen = true
  }
  return steps
}

function StepRow({ step, last, children }: { step: Step; last: boolean; children?: ReactNode }) {
  return (
    <li className="relative flex gap-3 rounded-[12px] px-2 py-2.5">
      {!last && <span aria-hidden className="absolute top-9 bottom-0 left-[19px] w-px bg-border" />}
      <StepMark state={step.state} />
      <div className="min-w-0 flex-1">
        <p className={cn('text-[13.5px] font-medium', step.state === 'pending' && 'text-fg-subtle')}>{step.title}</p>
        {step.detail && <p className="mt-0.5 text-[12.5px] leading-snug text-fg-muted">{step.detail}</p>}
        {step.state !== 'pending' && children && <div className="mt-2">{children}</div>}
      </div>
    </li>
  )
}

function StepMark({ state }: { state: StepState }) {
  return (
    <span
      className={cn(
        'relative z-10 mt-px flex size-[22px] shrink-0 items-center justify-center rounded-full',
        state === 'done' && 'bg-success text-bg',
        state === 'failed' && 'bg-danger text-white',
        state === 'running' && 'bg-surface shadow-[inset_0_0_0_1.5px_var(--warning)]',
        state === 'current' && 'bg-surface shadow-[inset_0_0_0_1.5px_var(--fg)]',
        state === 'pending' && 'bg-surface shadow-[inset_0_0_0_1.5px_var(--border-strong)]',
      )}
      aria-hidden
    >
      {state === 'done' && <Check className="size-3" strokeWidth={3} />}
      {state === 'failed' && <X className="size-3" strokeWidth={3} />}
      {state === 'running' && <span className="size-2 rounded-full bg-warning animate-pulse-dot" />}
    </span>
  )
}

/** A line with a state dot: what it is, and what it says. */
function Line({ name, text, tone, busy, onClick }: { name: string; text: string; tone: Tone; busy?: boolean; onClick?: () => void }) {
  const body = (
    <>
      <StatusDot info={{ label: text, tone, busy: !!busy }} className="mt-[5px]" />
      <span className="min-w-0 flex-1">
        <span className="font-medium">{name}</span>
        <span
          title={text.length > 120 ? text : undefined}
          className={cn('line-clamp-3 block leading-snug break-words', tone === 'danger' || tone === 'warning' ? toneText[tone] : 'text-fg-muted')}
        >
          {text}
        </span>
      </span>
    </>
  )
  return (
    <li>
      {onClick ? (
        <button type="button" onClick={onClick} className="flex w-full items-start gap-2 rounded-[8px] px-1.5 py-1 text-left text-[12.5px] hover:bg-surface-2">
          {body}
        </button>
      ) : (
        <div className="flex items-start gap-2 px-1.5 py-1 text-[12.5px]">{body}</div>
      )}
    </li>
  )
}

function useTokenAction<T>(fn: (token?: string) => Promise<T>, onDone: (r: T) => void) {
  const [asking, setAsking] = useState(false)
  const [token, setToken] = useState('')
  const run = useMutation({
    mutationFn: (t?: string) => fn(t),
    meta: { silent: true },
    onSuccess: (r) => {
      setAsking(false)
      setToken('')
      onDone(r)
    },
    onError: (e) => {
      // The move no longer keeps the Railway token: ask for it.
      if (/token is needed/.test(errorMessage(e))) setAsking(true)
      else toast.error(errorMessage(e))
    },
  })
  return { asking, setAsking, token, setToken, run }
}

function TokenPrompt({ id, token, setToken, onSubmit, onCancel, busy }: { id: string; token: string; setToken: (t: string) => void; onSubmit: () => void; onCancel: () => void; busy: boolean }) {
  return (
    <form
      className="mt-2 flex flex-col gap-2 rounded-[12px] bg-surface-2/70 p-3"
      onSubmit={(e) => {
        e.preventDefault()
        onSubmit()
      }}
    >
      <Field label="Railway API token" htmlFor={id} hint="The move no longer keeps it. It is used for this request only.">
        <Input id={id} type="password" autoComplete="off" spellCheck={false} autoFocus value={token} onChange={(e) => setToken(e.target.value)} />
      </Field>
      <div className="flex justify-end gap-1.5">
        <Button size="sm" variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        <Button size="sm" variant="secondary" type="submit" loading={busy} disabled={!token.trim()}>
          Continue
        </Button>
      </div>
    </form>
  )
}

function DataStep({ projectId, m, env, onSelect }: { projectId: UUID; m: Migration; env: MigrationEnv; onSelect: (id: UUID) => void }) {
  const qc = useQueryClient()
  const isOwner = useIsAdmin()
  const dbs = copiedDatabases(env)
  const switching = env.cutover && ['running', 'switched', 'moving-back'].includes(env.cutover.state)
  const running = env.copies.some((c) => c.state === 'running')
  const copy = useTokenAction(
    (token) => api.copyFromRailway(projectId, env.environmentId, { token }),
    (r) => qc.setQueryData(keys.migration(projectId), r),
  )
  return (
    <>
      <ul className="-mx-1.5 flex flex-col">
        {dbs.map((d) => {
          const c = env.copies.find((x) => x.serviceId === d.serviceId)
          const s = copySummary(c, d.engine)
          const when = c?.finishedAt && c.state !== 'running' ? ` · ${relativeTime(c.finishedAt)}` : ''
          return <Line key={d.serviceId} name={d.name} text={s.text + when} tone={s.tone} busy={s.busy} onClick={() => onSelect(d.serviceId)} />
        })}
      </ul>
      {isOwner && !switching && (
        <div className="mt-2 flex items-center gap-2">
          <Button size="sm" variant="secondary" loading={copy.run.isPending} disabled={running} onClick={() => copy.run.mutate(undefined)}>
            {env.copies.length > 0 ? 'Copy Again' : 'Copy the Data'}
          </Button>
          <span className="text-[12px] text-fg-muted">Replaces the data here; a backup is taken first.</span>
        </div>
      )}
      {copy.asking && (
        <TokenPrompt
          id={`copy-token-${env.environmentId}`}
          token={copy.token}
          setToken={copy.setToken}
          busy={copy.run.isPending}
          onCancel={() => copy.setAsking(false)}
          onSubmit={() => copy.run.mutate(copy.token.trim())}
        />
      )}
      {switching && <p className="mt-1.5 text-[12px] text-fg-muted">Traffic moved here: copying again would overwrite what was written since.</p>}
      {!m.hasToken && !switching && !copy.asking && (
        <p className="mt-1.5 text-[12px] text-fg-muted">The Railway token was dropped; copying asks for it.</p>
      )}
    </>
  )
}

function ServicesStep({ env, services, onSelect }: { env: MigrationEnv; services: CanvasService[]; onSelect: (id: UUID) => void }) {
  const ours = services.filter((s) => env.services.some((x) => x.serviceId === s.service.id))
  const status = ours.map((s) => ({ s, info: serviceStatusInfo(s.deployment) }))
  const running = status.filter((x) => x.info.tone === 'success').length
  const problems = status.filter((x) => x.info.tone !== 'success')
  return (
    <>
      <p className="text-[12.5px] text-fg-muted">
        {running} of {ours.length} running. Open each on its generated address before switching.
      </p>
      {problems.length > 0 && (
        <ul className="-mx-1.5 mt-1 flex flex-col">
          {problems.map(({ s, info }) => (
            <Line key={s.service.id} name={s.service.name} text={info.label} tone={info.tone} busy={info.busy} onClick={() => onSelect(s.service.id)} />
          ))}
        </ul>
      )}
    </>
  )
}

function CutoverSteps({ co }: { co: Cutover }) {
  return (
    <ul className="-mx-1.5 flex flex-col">
      {co.steps.map((st) => (
        <Line
          key={st.id}
          name={st.title}
          text={
            // A failure's reason is said once, above the steps.
            (st.state === 'failed' && co.state === 'failed' ? '' : st.detail) ||
            { pending: 'Waiting', running: 'In progress…', done: 'Done', failed: 'Failed', skipped: 'Skipped' }[st.state]
          }
          tone={st.state === 'done' ? 'success' : st.state === 'failed' ? 'danger' : st.state === 'running' ? 'warning' : 'neutral'}
          busy={st.state === 'running'}
        />
      ))}
    </ul>
  )
}

function SwitchStep({
  projectId,
  m,
  env,
  environment,
  services,
}: {
  projectId: UUID
  m: Migration
  env: MigrationEnv
  environment: Environment
  services: CanvasService[]
}) {
  const qc = useQueryClient()
  const isOwner = useIsAdmin()
  const [dialog, setDialog] = useState(false)
  const [confirmBack, setConfirmBack] = useState(false)
  const co = env.cutover
  const domains = services
    .filter((s) => env.services.some((x) => x.serviceId === s.service.id))
    .flatMap((s) => s.domains.filter((d) => d.kind === 'custom'))
  const back = useTokenAction(
    (token) => api.moveBack(projectId, env.environmentId, token),
    (r) => {
      qc.setQueryData(keys.migration(projectId), r)
      setConfirmBack(false)
    },
  )
  const canMoveBack = !!co && (co.state === 'switched' || co.state === 'failed') && (co.domains.some((d) => d.switched) || co.stopped.length > 0)
  const busy = co?.state === 'running' || co?.state === 'moving-back'
  const manual = co?.state === 'switched' ? co.domains.filter((d) => d.mode === 'manual') : []

  return (
    <>
      {busy && co && <CutoverSteps co={co} />}
      {co?.state === 'failed' && (
        <>
          <p title={co.error} className="line-clamp-4 text-[12.5px] leading-snug break-words text-danger">
            {co.error}
          </p>
          {co.steps.length > 0 && (
            <div className="mt-1.5">
              <CutoverSteps co={co} />
            </div>
          )}
        </>
      )}
      {co?.state === 'switched' && co.finishedAt && (
        <p className="text-[12.5px] text-fg-muted">
          Switched {relativeTime(co.finishedAt)}
          {co.pause ? '. The apps on Railway are paused.' : '.'}
        </p>
      )}
      {co?.state === 'moved-back' && co.finishedAt && (
        <p className="text-[12.5px] text-fg-muted">Moved back to Railway {relativeTime(co.finishedAt)}.</p>
      )}
      {!busy && domains.length > 0 && (
        <ul className="-mx-1.5 mt-1 flex flex-col">
          {domains.map((d) => {
            const st = domainState(d)
            const mine = manual.some((x) => x.domainId === d.id) && d.dns?.state !== 'live'
            return (
              <Line
                key={d.id}
                name={d.hostname}
                text={mine ? `${st.label}: change its record (in its domain settings)` : st.label}
                tone={st.tone}
                busy={st.busy}
              />
            )
          })}
        </ul>
      )}
      {!busy && domains.length === 0 && co?.state !== 'switched' && (
        <p className="text-[12.5px] text-fg-muted">No custom domains: switching pauses Railway and copies the data a last time.</p>
      )}
      {isOwner && !busy && (
        <div className="mt-2 flex flex-wrap gap-2">
          {co?.state !== 'switched' && (
            <Button size="sm" variant="primary" onClick={() => setDialog(true)}>
              {co?.state === 'failed' ? 'Try Again…' : 'Switch…'}
            </Button>
          )}
          {canMoveBack && (
            <Button size="sm" variant="outline" onClick={() => setConfirmBack(true)}>
              Move Back
            </Button>
          )}
        </div>
      )}
      {back.asking && (
        <TokenPrompt
          id={`back-token-${env.environmentId}`}
          token={back.token}
          setToken={back.setToken}
          busy={back.run.isPending}
          onCancel={() => back.setAsking(false)}
          onSubmit={() => back.run.mutate(back.token.trim())}
        />
      )}
      <CutoverDialog open={dialog} onOpenChange={setDialog} projectId={projectId} environment={environment} />
      <ConfirmDialog
        open={confirmBack}
        onOpenChange={setConfirmBack}
        title="Move back to Railway?"
        icon={<Undo2 />}
        description={
          <>
            Servera points the domains back at Railway
            {co?.stopped.length ? ' and starts the apps on Railway again' : ''}. What was written on Servera since the switch
            stays here; it is not copied back to {m.railwayProjectName}.
          </>
        }
        confirmLabel="Move Back"
        loading={back.run.isPending}
        onConfirm={() => back.run.mutate(undefined)}
      />
    </>
  )
}

function FinishStep({ projectId, m }: { projectId: UUID; m: Migration }) {
  const qc = useQueryClient()
  const isOwner = useIsAdmin()
  const [confirm, setConfirm] = useState(false)
  const finish = useMutation({
    mutationFn: () => api.finishMigration(projectId),
    onSuccess: (r) => {
      qc.setQueryData(keys.migration(projectId), r)
      toast.success('The move from Railway is finished')
    },
  })
  return (
    <>
      <p className="text-[12.5px] leading-snug text-fg-muted">
        Once everything works here, remove {m.railwayProjectName} on Railway so it stops running and billing.
      </p>
      <div className="mt-2 flex flex-wrap items-center gap-2">
        <a
          href={`https://railway.com/project/${encodeURIComponent(m.railwayProjectId)}/settings`}
          target="_blank"
          rel="noreferrer noopener"
          className="inline-flex h-7 items-center gap-1.5 rounded-lg px-3 text-[13px] font-medium text-fg shadow-[inset_0_0_0_1px_var(--border-strong)] hover:bg-surface-2"
        >
          Open on Railway <ExternalLink className="size-3" aria-hidden />
        </a>
        {isOwner && (
          <Button size="sm" variant="secondary" onClick={() => setConfirm(true)}>
            Finish
          </Button>
        )}
      </div>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title="Finish the move?"
        icon={<Flag />}
        description="Servera drops the Railway token it kept and this panel goes away. Nothing on Railway changes; remove the project there yourself."
        confirmLabel="Finish"
        loading={finish.isPending}
        onConfirm={() => finish.mutate()}
      />
    </>
  )
}
