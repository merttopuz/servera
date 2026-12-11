import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, RefreshCw, Undo2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/Button'
import { Choice } from '@/components/ui/Choice'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { DialogContent, DialogFooter, DialogRoot } from '@/components/ui/Dialog'
import { ErrorState } from '@/components/ui/EmptyState'
import { Input } from '@/components/ui/Input'
import { SkeletonRows } from '@/components/ui/Skeleton'
import { Spinner } from '@/components/ui/Spinner'
import { api, errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { ImageCard, UpdateStrip } from '../service/settings/ImageCard'
import { bytes, relativeTime } from '@/lib/format'
import { useIsAdmin } from '@/lib/queries'
import type { DBRebuild, PGVersionInfo } from '@/lib/types'
import { Setting } from '../service/settings/primitives'
import { SupportRow } from './SupportRow'
import type { ServicePanelContext } from '../service/ServicePanel'

const STEPS: Array<{ step: DBRebuild['step']; title: string }> = [
  { step: 'read-only', title: 'Pause writes' },
  { step: 'copying', title: 'Copy every database' },
  { step: 'verifying', title: 'Count the rows on both sides' },
  { step: 'switching', title: 'Restart on the new data' },
]

/**
 * What PostgreSQL a database runs (ADR 0027): its version, image and sorting, and the rebuild that
 * moves it to another image, major or collation, verified, with Roll Back until it is finished.
 */
export function VersionSetting({ ctx }: { ctx: ServicePanelContext }) {
  const { service, deployment } = ctx.node
  const envId = ctx.environment.id
  const qc = useQueryClient()
  const isOwner = useIsAdmin()
  const running = deployment?.status === 'active'
  const key = ['service', service.id, envId, 'db', 'version']
  const info = useQuery({
    queryKey: key,
    queryFn: () => api.dbVersion(service.id, envId),
    enabled: running,
    refetchInterval: (q) => {
      const rb = q.state.data?.rebuild
      return rb && (rb.status === 'running' || rb.step) ? 2000 : false
    },
  })
  const [open, setOpen] = useState(false)
  const [confirm, setConfirm] = useState<'rollback' | 'finish'>()
  const done = (msg: string) => {
    setConfirm(undefined)
    toast.success(msg)
    void qc.invalidateQueries({ queryKey: key })
  }
  const rollback = useMutation({
    mutationFn: () => api.dbRebuildRollback(service.id, envId),
    meta: { silent: true },
    onSuccess: () => done('Rolling back to the previous data'),
    onError: (e) => toast.error(errorMessage(e)),
  })
  const finish = useMutation({
    mutationFn: () => api.dbRebuildFinish(service.id, envId),
    meta: { silent: true },
    onSuccess: () => done('Rebuild finished: the previous data is removed'),
    onError: (e) => toast.error(errorMessage(e)),
  })
  const update = useMutation({
    mutationFn: () => api.dbUpdateImage(service.id, envId),
    meta: { silent: true },
    onSuccess: () => {
      ctx.markPending()
      toast.info('Deploy the database to run the newer build')
      void qc.invalidateQueries({ queryKey: key })
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  const d = info.data
  const rb = d?.rebuild
  const busy = !!rb && (rb.status === 'running' || (rb.status === 'switched' && !!rb.step))
  const switched = rb?.status === 'switched' && !rb.step
  // Recent: within three days of when the state was read.
  const recent = (iso: string | null) => !!iso && info.dataUpdatedAt - new Date(iso).getTime() < 3 * 86400_000

  return (
    <Setting
      title="Version"
      description="The PostgreSQL this database runs, and how it sorts text. A rebuild moves it to another version, image or sorting, verified, with Roll Back."
      keywords="version upgrade major postgres 16 17 18 image alpine collation locale sort rebuild"
      action={
        isOwner &&
        d &&
        !busy &&
        !switched && (
          <Button size="sm" variant="outline" icon={<RefreshCw className="size-3.5" />} onClick={() => setOpen(true)}>
            Rebuild…
          </Button>
        )
      }
    >
      {!running ? (
        <p className="text-[13px] text-fg-muted">Start the database to see its version.</p>
      ) : info.isError ? (
        <ErrorState message={errorMessage(info.error)} onRetry={() => void info.refetch()} />
      ) : !d ? (
        <SkeletonRows rows={2} />
      ) : (
        <div className="flex flex-col gap-3">
          <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 text-[13px]">
            <dt className="text-fg-muted">Version</dt>
            <dd className="font-medium">PostgreSQL {d.version}</dd>
            <SupportRow name="PostgreSQL" support={d.support} />
            <dt className="text-fg-muted">Sorting</dt>
            <dd>
              {d.collation}
              <span className="text-fg-muted">{d.codePoint ? ' · by code point' : ' · by language rules'}</span>
            </dd>
            <dt className="text-fg-muted">Size</dt>
            <dd>
              {bytes(d.sizeBytes)}
              {d.freeBytes > 0 && <span className="text-fg-muted"> · {bytes(d.freeBytes)} free on the volume</span>}
            </dd>
          </dl>

          <ImageCard
            image={d.image.split('@')[0]}
            about={
              d.serveraImage
                ? "Servera's image: PostgreSQL with 95 extensions, a new build with each Servera release."
                : "PostgreSQL's own extensions only. Rebuild onto Servera's image for pgvector, PostGIS, TimescaleDB, pg_cron and 90 more, and a sorting no system update can change."
            }
            update={
              d.updateImage && !busy && !switched ? (
                <UpdateStrip
                  title={`A newer build of PostgreSQL ${d.major}`}
                  detail="restarts for a few seconds"
                  action={
                    isOwner && (
                      <Button size="sm" variant="outline" loading={update.isPending} onClick={() => update.mutate()}>
                        Update
                      </Button>
                    )
                  }
                />
              ) : undefined
            }
          />

          {rb && busy && <Progress rb={rb} />}

          {rb && switched && (
            <div className="flex flex-col gap-3 rounded-[14px] bg-change-soft px-4 py-3.5">
              <div className="text-[13px] leading-snug">
                <p className="font-medium">
                  Rebuilt onto PostgreSQL {rb.doc.toMajor}: {rb.doc.tables.toLocaleString()} {rb.doc.tables === 1 ? 'table' : 'tables'},{' '}
                  {rb.doc.rows.toLocaleString()} rows verified on both sides.
                </p>
                <p className="mt-1 text-fg-muted">
                  The previous data ({bytes(rb.doc.sizeBytes)}) is kept until you finish. Roll Back restarts the database on it; what was
                  written since the switch {relativeTime(rb.switchedAt)} would be lost.
                </p>
              </div>
              {isOwner && (
                <div className="flex gap-2">
                  <Button size="sm" variant="outline" onClick={() => setConfirm('rollback')}>
                    Roll Back
                  </Button>
                  <Button size="sm" variant="outline" icon={<Check className="size-3.5" />} onClick={() => setConfirm('finish')}>
                    Finish
                  </Button>
                </div>
              )}
            </div>
          )}

          {rb?.status === 'failed' && recent(rb.finishedAt) && (
            <p className="text-[12.5px] leading-snug text-danger">
              The rebuild {relativeTime(rb.finishedAt)} did not complete: {rb.detail} The database runs as before.
            </p>
          )}
          {rb?.status === 'switched' && rb.detail && <p className="text-[12.5px] leading-snug text-danger">{rb.detail}</p>}
          {rb?.status === 'rolled-back' && recent(rb.finishedAt) && (
            <p className="text-[12.5px] text-fg-muted">Rolled back {relativeTime(rb.finishedAt)}: the database runs on its previous data.</p>
          )}
        </div>
      )}

      {d && <RebuildDialog open={open} onOpenChange={setOpen} info={d} serviceId={service.id} envId={envId} queryKey={key} />}
      <ConfirmDialog
        open={confirm === 'rollback'}
        onOpenChange={(o) => !o && setConfirm(undefined)}
        title="Roll back to the previous data?"
        description={`The database restarts on PostgreSQL ${rb?.doc.fromMajor ?? ''} and the data as it was at the switch. What was written since then is lost.`}
        confirmLabel="Roll Back"
        danger
        icon={<Undo2 className="size-5" />}
        loading={rollback.isPending}
        onConfirm={() => rollback.mutate()}
      />
      <ConfirmDialog
        open={confirm === 'finish'}
        onOpenChange={(o) => !o && setConfirm(undefined)}
        title="Finish the rebuild?"
        description={`The previous data (${bytes(rb?.doc.sizeBytes ?? 0)}) is removed and its space freed. Roll Back is no longer possible.`}
        confirmLabel="Finish"
        loading={finish.isPending}
        onConfirm={() => finish.mutate()}
      />
    </Setting>
  )
}

function Progress({ rb }: { rb: DBRebuild }) {
  if (rb.step === 'rolling-back') {
    return (
      <p className="flex items-center gap-2 rounded-[14px] bg-surface-2/60 px-4 py-3 text-[13px]">
        <Spinner className="size-3.5" /> Rolling back to the previous data…
      </p>
    )
  }
  const at = Math.max(
    0,
    STEPS.findIndex((s) => s.step === rb.step),
  )
  return (
    <div className="rounded-[14px] bg-surface-2/60 px-4 py-3">
      <p className="mb-2 text-[12.5px] text-fg-muted">
        Rebuilding onto PostgreSQL {rb.doc.toMajor}. Reads keep working; writes are refused until the copy is done.
      </p>
      <ol className="flex flex-col gap-1.5 text-[13px]">
        {STEPS.map((s, i) => (
          <li key={s.step} className={cn('flex items-center gap-2.5', i > at && 'text-fg-subtle')}>
            <span className="flex size-4 items-center justify-center" aria-hidden>
              {i < at ? <Check className="size-3.5 text-success" /> : i === at ? <Spinner className="size-3.5" /> : <span className="size-1.5 rounded-full bg-current" />}
            </span>
            {s.title}
          </li>
        ))}
      </ol>
    </div>
  )
}

function RebuildDialog({
  open,
  onOpenChange,
  info,
  serviceId,
  envId,
  queryKey,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  info: PGVersionInfo
  serviceId: string
  envId: string
  queryKey: unknown[]
}) {
  const qc = useQueryClient()
  const [version, setVersion] = useState<string>()
  const [keep, setKeep] = useState(false)
  const [image, setImage] = useState('')
  // "custom" is a custom image; with no Servera version to move to, it is the only choice.
  const target = version ?? info.targets[0] ?? 'custom'
  const custom = target === 'custom'
  const short = info.freeBytes > 0 && info.freeBytes < info.needBytes
  const errorRef = useRef<HTMLDivElement>(null)
  const start = useMutation({
    mutationFn: () =>
      api.dbRebuild(serviceId, envId, {
        ...(custom ? { image: image.trim() } : { version: target }),
        collation: keep ? 'keep' : 'codepoint',
      }),
    meta: { silent: true },
    onSuccess: () => {
      toast.success(custom ? `Rebuilding onto ${image.trim()}` : `Rebuilding onto PostgreSQL ${target}`)
      onOpenChange(false)
      void qc.invalidateQueries({ queryKey })
    },
  })
  // A refusal is read where it is said: the list above it is long.
  useEffect(() => {
    if (start.error) errorRef.current?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
  }, [start.error])
  const steps = [
    { title: 'Writes pause', detail: 'Reads keep working. Sessions in the middle of a write are ended, so nothing is lost after the copy starts.' },
    {
      title: 'Every database is copied',
      detail: `Into a new directory on the same volume, with its roles, owners, grants and extensions (${bytes(info.sizeBytes)}).`,
    },
    { title: 'Every table is counted on both sides', detail: 'If anything differs, the database goes back to writable and nothing changes.' },
    { title: 'The database restarts on the new data', detail: 'A few seconds. A base backup of it is taken right after.' },
    { title: 'The previous data stays until you finish', detail: 'Roll Back is a restart onto it.' },
  ]
  return (
    <DialogRoot
      open={open}
      onOpenChange={(o) => {
        if (!o) {
          setVersion(undefined)
          setKeep(false)
          setImage('')
          start.reset()
        }
        onOpenChange(o)
      }}
    >
      <DialogContent
        size="lg"
        title="Rebuild the database"
        description={`It runs PostgreSQL ${info.version}. The rebuild copies it onto a new image, verified, and keeps the previous data for Roll Back.`}
      >
        <div className="flex max-h-[58vh] flex-col gap-6 overflow-y-auto pr-1">
          <section>
            <h3 className="mb-2.5 px-1 text-[13px] font-semibold">Version</h3>
            <div className="grid grid-cols-2 gap-2" role="radiogroup" aria-label="Version">
              {info.targets.map((v) => (
                <Choice
                  key={v}
                  on={target === v}
                  onSelect={() => setVersion(v)}
                  title={`PostgreSQL ${v}`}
                  badge={v === info.targets[0] ? 'Newest' : v === info.major ? 'Current' : undefined}
                  text={
                    v === info.major
                      ? info.serveraImage
                        ? 'The same version, to change how it sorts.'
                        : "The same version, on Servera's image."
                      : `An upgrade from ${info.major}. Check PostgreSQL's release notes for changes your application may notice.`
                  }
                />
              ))}
              <Choice
                on={custom}
                onSelect={() => setVersion('custom')}
                title="Custom image"
                text="Citus, ParadeDB, PGroonga or your own build, on its own version."
              />
            </div>
            {custom && (
              <div className="mt-3 px-1">
                <Input
                  autoFocus
                  value={image}
                  onChange={(e) => setImage(e.target.value)}
                  placeholder="ghcr.io/acme/postgres:18"
                  spellCheck={false}
                  aria-label="Image"
                  className="font-mono text-[13px]"
                />
                <p className="mt-2 text-[12.5px] leading-snug text-fg-muted">
                  An image built on the official PostgreSQL image, with its entrypoint, variables and data directory. Servera reads its
                  version and checks it has every extension the database uses before anything is copied.
                </p>
              </div>
            )}
          </section>

          <section>
            <h3 className="mb-2.5 px-1 text-[13px] font-semibold">Sorting</h3>
            {info.keepLocale ? (
              <div className="grid grid-cols-2 gap-2" role="radiogroup" aria-label="Sorting">
                <Choice
                  on={!keep}
                  onSelect={() => setKeep(false)}
                  title="By code point"
                  badge="Recommended"
                  text="The same on every server and after every update: text indexes never need rebuilding. Sort by language per query or column."
                />
                <Choice
                  on={keep}
                  onSelect={() => setKeep(true)}
                  title={`Keep ${info.keepLocale}`}
                  text="Sorts by language rules, as now. A system update can change the order and require reindexing."
                />
              </div>
            ) : (
              <p className="rounded-[12px] bg-surface-2/60 px-4 py-3 text-[12.5px] leading-snug text-fg-muted">
                Text keeps sorting by code point, as it does now, with PostgreSQL&apos;s builtin collation where the version has it: no
                system update can change the order.
              </p>
            )}
          </section>

          <section>
            <h3 className="mb-2.5 px-1 text-[13px] font-semibold">What happens</h3>
            <ol className="divide-y divide-border overflow-hidden rounded-[16px] bg-surface-2/60 text-[13px]">
              {steps.map((st, i) => (
                <li key={st.title} className="flex gap-3 px-4 py-3">
                  <span className="w-3 shrink-0 font-medium text-fg-subtle tabular-nums">{i + 1}</span>
                  <span className="min-w-0 flex-1">
                    <span className="font-medium">{st.title}</span>
                    <span className="mt-0.5 block text-[12.5px] leading-snug text-fg-muted">{st.detail}</span>
                  </span>
                </li>
              ))}
            </ol>
          </section>

          {short ? (
            <ErrorState
              message={`The volume has ${bytes(info.freeBytes)} free; the rebuild needs about ${bytes(info.needBytes)}. Grow the volume in Settings → Storage first.`}
            />
          ) : (
            info.freeBytes > 0 && (
              <p className="px-1 text-[12.5px] text-fg-muted">
                Needs about {bytes(info.needBytes)} on the volume; {bytes(info.freeBytes)} is free.
              </p>
            )
          )}
          {start.error && (
            <div ref={errorRef}>
              <ErrorState message={errorMessage(start.error)} />
            </div>
          )}
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button variant="primary" loading={start.isPending} disabled={short || (custom && !image.trim())} onClick={() => start.mutate()}>
            Rebuild
          </Button>
        </DialogFooter>
      </DialogContent>
    </DialogRoot>
  )
}
