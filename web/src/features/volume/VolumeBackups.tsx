import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Archive, ArchiveRestore, CloudOff, CloudUpload, ShieldAlert, ShieldCheck, TriangleAlert } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { StatusBadge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Choice } from '@/components/ui/Choice'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { ErrorState } from '@/components/ui/EmptyState'
import { Select } from '@/components/ui/Input'
import { SkeletonRows } from '@/components/ui/Skeleton'
import { Tooltip } from '@/components/ui/Tooltip'
import { api, errorMessage } from '@/lib/api'
import { SCHEDULE_PRESETS, describeSchedule, presetOf } from '@/lib/backupSchedule'
import { cn } from '@/lib/cn'
import { absoluteTime, bytes, relativeTime } from '@/lib/format'
import { finishedBackup, keys, useBackups, useIsAdmin, useRecovery, type BackupWatch } from '@/lib/queries'
import { backupStatusInfo } from '@/lib/status'
import type { Backup, CanvasService, Environment, Volume } from '@/lib/types'

const KEEP_DAYS = [3, 7, 14, 30, 90]

/**
 * An app volume's backups (ADR 0035): whether and how often it is backed up, how the copy treats
 * the running app, the backups with their notes, and Restore.
 */
export function VolumeBackups({ environment, node, volume }: { environment: Environment; node: CanvasService; volume: Volume }) {
  const qc = useQueryClient()
  const canEdit = useIsAdmin()
  const serviceId = node.service.id
  const envId = environment.id
  const backupCfg = node.config.backup ?? {}
  const on = !!backupCfg.schedule
  const [requested, setRequested] = useState<BackupWatch | null>(null)
  const backups = useBackups(serviceId, envId, requested)
  const done = finishedBackup(backups.data, requested)
  const recovery = useRecovery(serviceId, envId)
  const [restoreTarget, setRestoreTarget] = useState<Backup | null>(null)
  const announced = useRef(new Set<string>())
  const refreshList = () => void qc.invalidateQueries({ queryKey: keys.backups(serviceId, envId) })

  useEffect(() => {
    if (!done || announced.current.has(done.id)) return
    announced.current.add(done.id)
    if (done.status === 'succeeded') toast.success(`${volume.name} backed up (${bytes(done.sizeBytes)})`)
    else toast.error(`The backup failed: ${done.statusDetail || 'unknown error'}`)
  }, [done, volume.name])

  const save = useMutation({
    mutationFn: (b: typeof backupCfg) => api.putConfig(serviceId, envId, { ...node.config, backup: { ...backupCfg, ...b } }),
    meta: { silent: true },
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.canvas(node.service.projectId, envId) }),
    onError: (e) => toast.error(errorMessage(e)),
  })
  const create = useMutation({
    mutationFn: () => api.createBackup(serviceId, envId),
    meta: { silent: true },
    onSuccess: () => {
      setRequested({ since: Date.now(), kind: 'volume' })
      refreshList()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const restore = useMutation({
    mutationFn: (b: Backup) => api.restoreBackup(b.id),
    meta: { silent: true },
    onSuccess: () => {
      setRestoreTarget(null)
      toast.success('Restored. The app started again on the restored files.')
      refreshList()
    },
    onError: (e) => {
      toast.error(errorMessage(e))
      refreshList()
    },
  })
  const running = create.isPending || (requested !== null && !done)
  const offsite = recovery.data?.offsite

  return (
    <div className="flex flex-col gap-7 px-7 pt-6 pb-10">
      {/* What protects this volume, in one card. */}
      <section
        aria-label="Backup settings"
        className={cn(
          'rounded-[18px] p-5 shadow-[inset_0_0_0_1px_var(--border)]',
          on ? 'bg-surface-2/60' : 'bg-warning-soft/30 shadow-[inset_0_0_0_1px_color-mix(in_oklab,var(--warning)_35%,transparent)]',
        )}
      >
        <div className="flex items-start gap-3.5">
          {on ? <ShieldCheck className="mt-0.5 size-5 shrink-0 text-success" aria-hidden /> : <ShieldAlert className="mt-0.5 size-5 shrink-0 text-warning" aria-hidden />}
          <div className="min-w-0 flex-1">
            <p className="text-[15px] font-semibold tracking-tight">
              {on ? `Backed up ${describeSchedule(backupCfg.schedule)}, kept ${backupCfg.retentionDays ?? 14} days` : 'Not backed up'}
            </p>
            <p className="mt-1 text-[13px] text-fg-muted">
              {!on
                ? 'If this server is lost or a file is deleted by mistake, what is on this volume is gone. Backups copy it every day.'
                : offsite
                  ? 'Each copy is encrypted and leaves this server, so it survives losing the machine.'
                  : 'Copies stay on this server: they help with a mistake, not with losing the machine. An owner can send them off-site in Settings → Backups.'}
            </p>
          </div>
          {!on && canEdit && (
            <Button variant="primary" size="sm" loading={save.isPending} onClick={() => save.mutate({ schedule: SCHEDULE_PRESETS[0].cron, retentionDays: 7 })}>
              Turn On
            </Button>
          )}
        </div>

        {on && canEdit && (
          <div className="mt-5 flex flex-col gap-4 border-t border-border pt-5">
            <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
              <label className="flex items-center gap-2.5 text-[13px] whitespace-nowrap text-fg-muted">
                How often
                <Select
                  aria-label="How often"
                  className="h-8 w-40"
                  value={presetOf(backupCfg.schedule)}
                  onChange={(e) => {
                    const p = SCHEDULE_PRESETS.find((x) => x.id === e.target.value)
                    if (p) save.mutate({ schedule: p.cron })
                  }}
                >
                  {SCHEDULE_PRESETS.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.label}
                    </option>
                  ))}
                  {presetOf(backupCfg.schedule) === 'custom' && <option value="custom">{backupCfg.schedule}</option>}
                </Select>
              </label>
              <label className="flex items-center gap-2.5 text-[13px] whitespace-nowrap text-fg-muted">
                Keep for
                <Select
                  aria-label="Keep for"
                  className="h-8 w-32"
                  value={String(backupCfg.retentionDays ?? 14)}
                  onChange={(e) => save.mutate({ retentionDays: Number(e.target.value) })}
                >
                  {[...new Set([...KEEP_DAYS, backupCfg.retentionDays ?? 14])]
                    .sort((a, b) => a - b)
                    .map((d) => (
                      <option key={d} value={d}>
                        {d} days
                      </option>
                    ))}
                </Select>
              </label>
            </div>
            <div role="radiogroup" aria-label="While the volume is copied" className="grid grid-cols-2 gap-2.5">
              <Choice
                on={!backupCfg.pause}
                onSelect={() => save.mutate({ pause: false })}
                title="Keep the app running"
                text="No interruption. A file written during the copy may be copied half-written; the backup names any that changed."
              />
              <Choice
                on={!!backupCfg.pause}
                onSelect={() => save.mutate({ pause: true })}
                title="Pause the app"
                text="Every file copied whole, as at one moment. Requests wait while it is copied. For SQLite and other database files."
              />
            </div>
          </div>
        )}
      </section>

      <section aria-labelledby="volume-backups-list">
        <div className="mb-2.5 flex items-center gap-3 px-1">
          <h3 id="volume-backups-list" className="text-[13px] font-semibold text-fg-muted">
            Backups
          </h3>
          {/* One backup now, scheduled or not (before a risky change, say): an extra, not a duty. */}
          <Button variant="ghost" size="sm" className="ml-auto" icon={<Archive className="size-3.5" />} loading={running} onClick={() => create.mutate()}>
            Back Up Now
          </Button>
        </div>
        {backups.isPending ? (
          <SkeletonRows rows={3} />
        ) : backups.isError ? (
          <ErrorState message={errorMessage(backups.error)} onRetry={() => void backups.refetch()} />
        ) : backups.data.length === 0 ? (
          <p className="rounded-[14px] bg-surface-2/50 px-4 py-6 text-center text-[13px] text-fg-muted">
            {on ? 'The first backup runs on the schedule, or now with Back Up Now.' : 'No backups yet.'}
          </p>
        ) : (
          <ul className="flex flex-col gap-2">
            {backups.data.map((b) => (
              <BackupRow key={b.id} b={b} canRestore={canEdit} onRestore={() => setRestoreTarget(b)} />
            ))}
          </ul>
        )}
      </section>

      <ConfirmDialog
        open={restoreTarget !== null}
        onOpenChange={(o) => !o && setRestoreTarget(null)}
        title="Restore this backup?"
        description={
          restoreTarget
            ? `${volume.name} gets the files from ${absoluteTime(restoreTarget.createdAt)}. ${node.service.name} stops while they are put back and starts again after. What the volume holds now is backed up first, so this can be undone.`
            : undefined
        }
        confirmLabel="Restore"
        danger
        loading={restore.isPending}
        onConfirm={() => restoreTarget && restore.mutate(restoreTarget)}
      />
    </div>
  )
}

const TRIGGER: Record<string, string> = {
  schedule: 'Scheduled',
  manual: 'By hand',
  'pre-restore': 'Before a restore',
  'pre-delete': 'Before deletion',
}

function BackupRow({ b, canRestore, onRestore }: { b: Backup; canRestore: boolean; onRestore: () => void }) {
  const note = b.statusDetail
  const failed = b.status === 'failed'
  return (
    <li className="flex items-center gap-3.5 rounded-[14px] bg-surface-2/60 py-3 pr-3 pl-4 shadow-[inset_0_0_0_1px_var(--border)]">
      <StatusBadge info={backupStatusInfo(b.status)} className="w-[92px] justify-center" />
      <div className="min-w-0 flex-1">
        <p className="text-[14px]">
          <time dateTime={b.createdAt} title={absoluteTime(b.createdAt)}>
            {relativeTime(b.createdAt)}
          </time>
          {b.sizeBytes > 0 && <span className="text-fg-muted"> · {bytes(b.sizeBytes)}</span>}
          <span className="text-fg-muted"> · {TRIGGER[b.trigger] ?? b.trigger}</span>
        </p>
        {note && (
          <p className={cn('mt-0.5 flex items-start gap-1.5 text-[12.5px]', failed ? 'text-danger' : 'text-warning')} title={note}>
            {!failed && <TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden />}
            <span className="line-clamp-2">{note}</span>
          </p>
        )}
      </div>
      {b.offsiteStatus === 'uploaded' ? (
        <Tooltip content="Encrypted copy off-site">
          <span tabIndex={0} aria-label="Off-site" className="inline-flex text-success">
            <CloudUpload className="size-4" />
          </span>
        </Tooltip>
      ) : b.status === 'succeeded' ? (
        <Tooltip content={b.offsiteStatus === 'failed' ? `Off-site copy failed (retried): ${b.offsiteDetail ?? ''}` : 'On this server only'}>
          <span tabIndex={0} aria-label="On this server only" className={cn('inline-flex', b.offsiteStatus === 'failed' ? 'text-danger' : 'text-fg-subtle')}>
            <CloudOff className="size-4" />
          </span>
        </Tooltip>
      ) : null}
      {canRestore && (
        <Button size="sm" variant="outline" className="bg-transparent" icon={<ArchiveRestore className="size-3.5" />} disabled={b.status !== 'succeeded'} onClick={onRestore}>
          Restore
        </Button>
      )}
    </li>
  )
}
