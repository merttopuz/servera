import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { ArrowLeft, Check, ExternalLink, Globe, HardDrive, KeyRound, ListChecks, TriangleAlert } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { ServiceIcon } from '@/components/ServiceIcon'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { DialogContent, DialogFooter, DialogRoot } from '@/components/ui/Dialog'
import { ErrorState } from '@/components/ui/EmptyState'
import { Field, Input } from '@/components/ui/Input'
import { api, errorMessage } from '@/lib/api'
import { useWorkspace } from '@/lib/workspace'
import { cn } from '@/lib/cn'
import { pluralize } from '@/lib/format'
import { keys } from '@/lib/queries'
import { dnsState } from '@/lib/domainState'
import { toneText } from '@/lib/status'
import type { ImportDomain, ImportPlan, ImportServicePlan, RailwayProject } from '@/lib/types'

type Step = 'token' | 'project' | 'review'

const STEPS: Array<{ id: Step; label: string }> = [
  { id: 'token', label: 'Token' },
  { id: 'project', label: 'Project' },
  { id: 'review', label: 'Review' },
]

/**
 * Imports a Railway project, every environment by default: services, variables, domains and
 * volumes are recreated in a new Servera project, each environment with its own services and
 * settings (a branch per environment, for instance).
 */
export function ImportRailwayDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const { current: workspace } = useWorkspace()
  const [step, setStep] = useState<Step>('token')
  const [token, setToken] = useState('')
  const [projects, setProjects] = useState<RailwayProject[]>([])
  const [projectId, setProjectId] = useState('')
  const [deploy, setDeploy] = useState(true)
  const [copyData, setCopyData] = useState(false)
  const [environmentIds, setEnvironmentIds] = useState<string[]>([])
  const [plan, setPlan] = useState<ImportPlan | null>(null)
  const qc = useQueryClient()
  const navigate = useNavigate()

  const reset = () => {
    setStep('token')
    setToken('')
    setProjects([])
    setProjectId('')
    setEnvironmentIds([])
    setPlan(null)
  }

  const listProjects = useMutation({
    mutationFn: api.railwayProjects,
    meta: { silent: true },
    onSuccess: (ps) => {
      setProjects(ps)
      const first = ps[0]
      if (first) selectProject(first)
      setStep('project')
    },
  })
  const loadPlan = useMutation({
    mutationFn: api.railwayPlan,
    meta: { silent: true },
    onSuccess: (p) => {
      setPlan(p)
      setStep('review')
    },
  })
  const runImport = useMutation({
    mutationFn: api.railwayImport,
    meta: { silent: true },
    onSuccess: (res) => {
      // Problems found while creating (a taken domain, a port) were not in the reviewed plan.
      const all = (p: ImportPlan) =>
        p.environments.flatMap((e) =>
          e.services.flatMap((sv) => sv.warnings.map((w) => `${sv.name} (${e.name}): ${w}`)),
        )
      const before = new Set(plan ? all(plan) : [])
      const added = all(res.plan).filter((w) => !before.has(w))
      if (added.length) {
        toast.warning(`Imported with ${pluralize(added.length, 'problem')}: ${added.join('; ')}`, { duration: 20000 })
      }
      if (res.copyingData?.length) {
        toast.info(`Copying data of ${res.copyingData.join(', ')} from Railway: see the database's deployment log`)
      }
      void qc.invalidateQueries({ queryKey: keys.projects })
      onOpenChange(false)
      reset()
      void navigate({
        to: '/projects/$projectId',
        params: { projectId: res.project.id },
        search: { env: res.environment.id },
      })
    },
  })

  function selectProject(p: RailwayProject) {
    setProjectId(p.id)
    // Everything by default: a project is all of its environments.
    setEnvironmentIds(p.environments.map((e) => e.id))
  }

  const project = projects.find((p) => p.id === projectId)
  const request = { token, projectId, environmentIds }
  const serviceCount = plan ? new Set(plan.environments.flatMap((e) => e.services.map((s) => s.railwayId))).size : 0
  const importRequest = { ...request, deploy: deploy || copyData, copyData, workspaceId: workspace?.id }
  const error = listProjects.error ?? loadPlan.error ?? runImport.error

  return (
    <DialogRoot
      open={open}
      onOpenChange={(o) => {
        if (!o) reset()
        onOpenChange(o)
      }}
    >
      <DialogContent
        title="Import from Railway"
        description="Recreate a Railway project's services, variables, domains and volumes in Servera."
        size="xl"
      >
        <ol className="mb-5 flex items-center gap-2 text-xs" aria-label="Import steps">
          {STEPS.map((s, i) => {
            const idx = STEPS.findIndex((x) => x.id === step)
            const done = i < idx
            const current = i === idx
            return (
              <li key={s.id} className="flex items-center gap-2" aria-current={current ? 'step' : undefined}>
                {i > 0 && <span className="h-px w-6 bg-border" aria-hidden />}
                <span
                  className={cn(
                    'inline-flex size-5 items-center justify-center rounded-full border text-[11px] font-medium',
                    current && 'border-accent bg-accent text-accent-fg',
                    done && 'border-success/40 bg-success-soft text-success',
                    !current && !done && 'border-border text-fg-subtle',
                  )}
                >
                  {done ? <Check className="size-3" /> : i + 1}
                </span>
                <span className={current ? 'font-medium text-fg' : 'text-fg-muted'}>{s.label}</span>
              </li>
            )
          })}
        </ol>

        {step === 'token' && (
          <form
            className="flex flex-col gap-4"
            onSubmit={(e) => {
              e.preventDefault()
              listProjects.mutate(token.trim())
            }}
          >
            <Field
              label="Railway API token"
              htmlFor="railway-token"
              hint={
                <>
                  Create an account or team token at{' '}
                  <a
                    href="https://railway.com/account/tokens"
                    target="_blank"
                    rel="noreferrer noopener"
                    className="inline-flex items-center gap-0.5 text-accent-text hover:underline"
                  >
                    railway.com/account/tokens
                    <ExternalLink className="size-3" />
                  </a>
                  . Servera keeps it, encrypted, for the cutover (pausing the apps and copying the data a last
                  time) and drops it when you finish the move.
                </>
              }
            >
              <Input
                id="railway-token"
                type="password"
                autoComplete="off"
                autoFocus
                required
                spellCheck={false}
                value={token}
                onChange={(e) => setToken(e.target.value)}
              />
            </Field>
            {error && <ErrorState message={errorMessage(error)} />}
            <DialogFooter>
              <Button variant="ghost" onClick={() => onOpenChange(false)}>
                Cancel
              </Button>
              <Button
                type="submit"
                variant="primary"
                icon={<KeyRound className="size-4" />}
                loading={listProjects.isPending}
                disabled={!token.trim()}
              >
                Continue
              </Button>
            </DialogFooter>
          </form>
        )}

        {step === 'project' && (
          <form
            className="flex flex-col gap-4"
            onSubmit={(e) => {
              e.preventDefault()
              loadPlan.mutate(request)
            }}
          >
            {projects.length === 0 ? (
              <p className="rounded-lg border border-dashed border-border px-4 py-6 text-center text-[13px] text-fg-muted">
                This token has no access to any Railway project.
              </p>
            ) : (
              <fieldset className="flex flex-col gap-1.5">
                <legend className="mb-1.5 text-xs font-medium text-fg-muted">Project</legend>
                <div className="flex max-h-64 flex-col gap-1.5 overflow-y-auto pr-1">
                  {projects.map((p) => (
                    <label
                      key={p.id}
                      className={cn(
                        'flex cursor-pointer items-center gap-3 rounded-lg border px-3 py-2.5 transition-colors',
                        p.id === projectId ? 'border-accent bg-accent-soft' : 'border-border hover:bg-surface-2',
                      )}
                    >
                      <input
                        type="radio"
                        name="railway-project"
                        className="accent-[var(--accent)]"
                        checked={p.id === projectId}
                        onChange={() => selectProject(p)}
                      />
                      <span className="min-w-0 flex-1 truncate text-[13px] font-medium">{p.name}</span>
                      <span className="text-xs text-fg-muted">
                        {pluralize(p.services, 'service')} · {pluralize(p.environments.length, 'environment')}
                      </span>
                    </label>
                  ))}
                </div>
              </fieldset>
            )}
            {project && project.environments.length > 0 && (
              <fieldset className="flex flex-col gap-2">
                <legend className="mb-1 text-[13px] font-medium">Environments</legend>
                <div className="divide-y divide-border overflow-hidden rounded-[14px] bg-surface-2/60">
                  {[...project.environments]
                    .sort((a, b) => Number(b.name === 'production') - Number(a.name === 'production'))
                    .map((e) => {
                      const on = environmentIds.includes(e.id)
                      return (
                        <label
                          key={e.id}
                          className="flex min-h-[44px] cursor-pointer items-center gap-3 px-4 text-[13.5px]"
                        >
                          <input
                            type="checkbox"
                            className="accent-[var(--accent)]"
                            checked={on}
                            onChange={() =>
                              setEnvironmentIds((ids) => (on ? ids.filter((x) => x !== e.id) : [...ids, e.id]))
                            }
                          />
                          <span className="flex-1 font-medium">{e.name}</span>
                          {e.name === 'production' && (
                            <span className="text-[12px] text-fg-muted">Main environment</span>
                          )}
                        </label>
                      )
                    })}
                </div>
                <p className="text-[12px] leading-relaxed text-fg-muted">
                  Each environment comes over with its own services, branches, variables and domains, as on Railway.
                </p>
              </fieldset>
            )}
            {error && <ErrorState message={errorMessage(error)} />}
            <DialogFooter>
              <Button variant="ghost" icon={<ArrowLeft className="size-4" />} onClick={() => setStep('token')}>
                Back
              </Button>
              <Button
                type="submit"
                variant="primary"
                loading={loadPlan.isPending}
                disabled={!projectId || environmentIds.length === 0}
              >
                Review Import
              </Button>
            </DialogFooter>
          </form>
        )}

        {step === 'review' && plan && (
          <div className="flex flex-col gap-4">
            <ImportPlanView plan={plan} />
            <label className="flex items-center gap-2 text-[13px]">
              <input type="checkbox" checked={deploy} onChange={(e) => setDeploy(e.target.checked)} />
              Deploy every service after the import, in every environment (databases first)
            </label>
            {plan.environments.some((e) =>
              e.services.some((s) => s.template === 'postgres' || s.template === 'mongo' || s.template === 'valkey'),
            ) && (
              <label className="flex items-start gap-2 text-[13px]">
                <input
                  type="checkbox"
                  className="mt-0.5"
                  checked={copyData}
                  onChange={(e) => setCopyData(e.target.checked)}
                />
                <span>
                  Copy the database data too (Postgres, MySQL, MariaDB, MongoDB, Redis)
                  <span className="block text-xs text-fg-muted">
                    Servera opens a temporary TCP proxy on each Railway database, copies the data (Postgres and
                    MongoDB over an encrypted connection, Redis by replication), and removes the proxy again. While it
                    exists, the database is reachable from the internet (password protected). Progress shows in each
                    database's deployment log.
                  </span>
                </span>
              </label>
            )}
            {error && <ErrorState message={errorMessage(error)} />}
            <DialogFooter>
              <Button variant="ghost" icon={<ArrowLeft className="size-4" />} onClick={() => setStep('project')}>
                Back
              </Button>
              <Button variant="primary" loading={runImport.isPending} onClick={() => runImport.mutate(importRequest)}>
                {copyData ? 'Import, deploy and copy data' : deploy ? 'Import and deploy' : 'Import'}
                {plan.environments.length > 1
                  ? ` ${pluralize(plan.environments.length, 'environment')}`
                  : ` ${pluralize(serviceCount, 'service')}`}
              </Button>
            </DialogFooter>
          </div>
        )}
      </DialogContent>
    </DialogRoot>
  )
}

export function ImportPlanView({ plan }: { plan: ImportPlan }) {
  const warnings = plan.environments.reduce((n, e) => n + e.services.reduce((m, s) => m + s.warnings.length, 0), 0)
  const checklist = [
    ...plan.checklist,
    ...plan.environments.flatMap((e) => e.checklist.map((c) => (plan.environments.length > 1 ? `${e.name}: ${c}` : c))),
  ]
  return (
    <div className="flex max-h-[38vh] flex-col gap-6 overflow-y-auto pr-1">
      <div className="flex flex-wrap items-center gap-2 text-[13px]">
        <span className="text-[15px] font-semibold">{plan.projectName}</span>
        <span className="text-fg-muted">
          {pluralize(plan.environments.length, 'environment')} ·{' '}
          {pluralize(new Set(plan.environments.flatMap((e) => e.services.map((s) => s.railwayId))).size, 'service')}
        </span>
        {warnings > 0 && (
          <Badge tone="warning">
            <TriangleAlert className="size-3" /> {pluralize(warnings, 'warning')}
          </Badge>
        )}
      </div>

      {plan.environments.map((e, i) => (
        <section key={e.railwayId}>
          <h3 className="mb-2.5 flex items-baseline gap-2 px-1">
            <span className="text-[15px] font-semibold">{e.name}</span>
            <span className="text-[12px] text-fg-muted">
              {pluralize(e.services.length, 'service')}
              {e.sharedVariables.length > 0 && ` · ${pluralize(e.sharedVariables.length, 'shared variable')}`}
              {i === 0 && plan.environments.length > 1 && ' · main environment'}
            </span>
          </h3>
          <ul className="divide-y divide-border overflow-hidden rounded-[16px] bg-surface-2/60">
            {e.services.map((s) => (
              <ImportServiceRow key={s.railwayId} svc={s} />
            ))}
          </ul>
        </section>
      ))}

      {plan.domains && plan.domains.length > 0 && <ImportDomains domains={plan.domains} multi={plan.environments.length > 1} />}

      {checklist.length > 0 && (
        <section className="rounded-[16px] bg-surface-2/60 p-4">
          <h3 className="mb-2 flex items-center gap-1.5 text-[12px] font-semibold text-fg-muted">
            <ListChecks className="size-3.5" /> After the import
          </h3>
          <ul className="flex list-disc flex-col gap-1 pl-5 text-[13px] text-fg-muted">
            {checklist.map((c) => (
              <li key={c}>{c}</li>
            ))}
          </ul>
        </section>
      )}
    </div>
  )
}

function ImportServiceRow({ svc }: { svc: ImportServicePlan }) {
  const src = svc.config.source
  const source =
    src.type === 'repo'
      ? `${src.repo ?? ''}${src.branch ? ` @ ${src.branch}` : ''}${src.rootDir ? ` · ${src.rootDir}` : ''}`
      : src.type === 'image'
        ? src.image
        : 'No source'
  const builder = src.type === 'repo' ? svc.config.build.builder || 'railpack' : null
  return (
    <li className="px-4 py-3.5">
      <div className="flex items-start gap-3">
        <ServiceIcon
          service={{
            template: svc.template ?? '',
            icon: svc.template ?? '',
            kind: svc.kind,
          }}
          source={svc.config.source}
          size="sm"
        />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[13px] font-medium">{svc.name}</span>
            <Badge>{svc.kind === 'database' ? (svc.template ?? 'database') : 'app'}</Badge>
            {builder && <Badge tone="info">{builder}</Badge>}
          </div>
          <p className="mt-0.5 truncate font-mono text-xs text-fg-muted" title={source}>
            {source}
          </p>
          <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-muted">
            <span>{pluralize(svc.variables.length, 'variable')}</span>
            {svc.generateDomain && (
              <span className="inline-flex items-center gap-1">
                <Globe className="size-3" /> Generated domain
                {svc.domainPort ? ` → :${svc.domainPort}` : ''}
              </span>
            )}
            {svc.customDomains.map((d) => (
              <span key={d} className="inline-flex items-center gap-1">
                <Globe className="size-3" /> {d}
              </span>
            ))}
            {svc.volumeMount && (
              <span className="inline-flex items-center gap-1">
                <HardDrive className="size-3" /> {svc.volumeMount}
              </span>
            )}
          </div>
          {svc.warnings.length > 0 && (
            <ul className="mt-2 flex flex-col gap-1">
              {svc.warnings.map((w) => (
                <li key={w} className="flex items-start gap-1.5 text-xs text-warning">
                  <TriangleAlert className="mt-0.5 size-3 shrink-0" />
                  {w}
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </li>
  )
}

/**
 * The custom domains, where they point now and what happens to them. The import never changes DNS:
 * Railway keeps serving them until the cutover, from the project's "Moving from Railway" panel.
 */
function ImportDomains({ domains, multi }: { domains: ImportDomain[]; multi: boolean }) {
  return (
    <section>
      <h3 className="mb-1 px-1 text-[15px] font-semibold">Domains</h3>
      <p className="mb-2.5 px-1 text-[12.5px] leading-relaxed text-fg-muted">
        Each is added to Servera, and DNS stays as it is: Railway keeps serving them until you switch, from the
        project&apos;s Moving from Railway panel.
      </p>
      <ul className="divide-y divide-border overflow-hidden rounded-[16px] bg-surface-2/60">
        {domains.map((d) => {
          const now = dnsState(d.state, d.provider)
          return (
            <li key={d.environment + d.hostname} className="flex items-center gap-3 px-4 py-3">
              <span className="min-w-0 flex-1">
                <span className="block truncate font-mono text-[13px]">{d.hostname}</span>
                <span className="text-[12px] text-fg-muted">
                  {d.service}
                  {multi ? ` · ${d.environment}` : ''} · <span className={toneText[now.tone]}>{now.label}</span>
                </span>
              </span>
              <span className="shrink-0 text-right text-[12px] text-fg-muted">
                {d.cloudflare
                  ? 'Switched through Cloudflare'
                  : d.dnsHost === 'Cloudflare'
                    ? 'On Cloudflare: connect it to switch for you'
                    : 'You change its record'}
              </span>
            </li>
          )
        })}
      </ul>
    </section>
  )
}
