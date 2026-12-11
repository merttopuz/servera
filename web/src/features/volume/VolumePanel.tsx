import * as RT from '@radix-ui/react-tabs'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowUpRight, FolderInput, HardDrive, Info, Server, Trash2, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/Button'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { ErrorState } from '@/components/ui/EmptyState'
import { Skeleton } from '@/components/ui/Skeleton'
import { TabsContent, TabsRoot } from '@/components/ui/Tabs'
import { api, errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { bytes, relativeTime } from '@/lib/format'
import { isTypingTarget, overlayOpen } from '@/lib/platform'
import { keys, useIsAdmin, useNodes } from '@/lib/queries'
import type { CanvasService, Environment, Volume } from '@/lib/types'
import { TimeChart } from '../observability/TimeChart'
import { Setting, SettingsSection } from '../service/settings/primitives'
import { VolumeBackups } from './VolumeBackups'

/** The chart colour of a volume (--series-7), the same in its bar of the server's disk. */
const VOLUME_SLOT = 6

const RANGES = [
  { id: '1h', label: '1H', since: '1h' },
  { id: '6h', label: '6H', since: '6h' },
  { id: '24h', label: '24H', since: '24h' },
  { id: '7d', label: '7D', since: '168h' },
] as const

/**
 * A volume in a sheet of its own, opened from the strip under its service's card: how full it has
 * been, where it is mounted and on which server, and what can be done with it. A volume shares its
 * server's disk (there is no size of its own to set): the disk's free space is what it can grow
 * into.
 */
export function VolumePanel({
  projectId,
  environment,
  node,
  volume,
  onClose,
  onOpenService,
}: {
  projectId: string
  environment: Environment
  node: CanvasService
  volume: Volume
  onClose: () => void
  onOpenService: () => void
}) {
  const [tab, setTab] = useState<'metrics' | 'backups' | 'settings'>('metrics')
  // A database's volume is backed up as the database (dumps, base backups), in its own Backups tab.
  const isDatabase = node.service.kind === 'database'
  const nodes = useNodes(30_000)
  const server = nodes.data?.find((n) => n.id === volume.nodeId)
  const multi = (nodes.data?.length ?? 0) > 1

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !isTypingTarget(e.target) && !overlayOpen()) onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  return (
    <aside
      aria-label={`${volume.name} volume`}
      data-inspector
      className="absolute top-3 right-3 bottom-3 z-40 flex w-[clamp(560px,58vw,1040px)] flex-col overflow-hidden rounded-[22px] bg-surface shadow-[0_30px_80px_-20px_rgb(0_0_0/0.45),0_0_0_0.5px_var(--border-strong)] animate-slide-in"
    >
      <header className="flex items-center gap-3.5 px-7 pt-6 pb-4">
        <HardDrive className="size-10 shrink-0 stroke-[1.5] text-fg" aria-hidden />
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-[22px] leading-tight font-bold tracking-tight">{volume.name}</h2>
          <p className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[13px] text-fg-muted">
            <span className="shrink-0">Volume of</span>
            <button type="button" onClick={onOpenService} className="inline-flex min-w-0 items-center gap-0.5 text-fg hover:underline">
              <span className="truncate">{node.service.name}</span>
              <ArrowUpRight className="size-3 shrink-0 text-fg-muted" />
            </button>
            {multi && server && (
              <>
                <span aria-hidden>·</span>
                <span className="truncate">on {server.name}</span>
              </>
            )}
          </p>
        </div>
        <button
          type="button"
          aria-label="Close (Esc)"
          onClick={onClose}
          className="-mr-1.5 inline-flex size-9 shrink-0 items-center justify-center text-fg-muted transition-colors hover:text-fg"
        >
          <X className="size-6 stroke-[1.75]" />
        </button>
      </header>
      <TabsRoot value={tab} onValueChange={(v) => setTab(v as 'metrics' | 'backups' | 'settings')} className="flex min-h-0 flex-1 flex-col">
        <RT.List aria-label="Volume sections" className="flex items-end gap-6 border-b border-border px-7">
          {(isDatabase ? (['metrics', 'settings'] as const) : (['metrics', 'backups', 'settings'] as const)).map((t) => (
            <RT.Trigger
              key={t}
              value={t}
              className={cn(
                'relative flex h-11 items-center text-[14px] font-medium text-fg-muted capitalize transition-colors hover:text-fg',
                'after:absolute after:inset-x-0 after:-bottom-px after:h-[2px] after:rounded-full after:bg-transparent after:transition-colors',
                'data-[state=active]:text-fg data-[state=active]:after:bg-fg',
              )}
            >
              {t}
            </RT.Trigger>
          ))}
        </RT.List>
        <div className="relative min-h-0 flex-1 overflow-hidden">
          <TabsContent value="metrics" className="h-full overflow-y-auto focus:outline-none">
            <VolumeMetrics projectId={projectId} environment={environment} node={node} volume={volume} free={server?.capacity?.diskFree} total={server?.capacity?.diskBytes} serverName={server?.name} />
          </TabsContent>
          {!isDatabase && (
            <TabsContent value="backups" className="h-full overflow-y-auto focus:outline-none">
              <VolumeBackups environment={environment} node={node} volume={volume} />
            </TabsContent>
          )}
          <TabsContent value="settings" className="h-full overflow-y-auto focus:outline-none">
            <VolumeSettings environment={environment} node={node} volume={volume} serverName={server?.name} free={server?.capacity?.diskFree} total={server?.capacity?.diskBytes} multi={multi} onDeleted={onClose} onOpenService={onOpenService} />
          </TabsContent>
        </div>
      </TabsRoot>
    </aside>
  )
}

function VolumeMetrics({
  projectId,
  environment,
  node,
  volume,
  free,
  total,
  serverName,
}: {
  projectId: string
  environment: Environment
  node: CanvasService
  volume: Volume
  free?: number
  total?: number
  serverName?: string
}) {
  const [range, setRange] = useState<(typeof RANGES)[number]>(RANGES[2])
  const series = useQuery({
    queryKey: ['volume-usage', projectId, environment.id, node.service.id, range.since],
    queryFn: () => api.observability(projectId, environment.id, 'disk', range.since, [node.service.id]),
    refetchInterval: 60_000,
  })
  const line = series.data?.series.find((s) => s.id === volume.id)
  const values = line?.values ?? []
  const latest = [...values].reverse().find((v) => v != null) ?? volume.usedBytes
  const first = values.find((v) => v != null)
  const growth = first != null && latest != null ? latest - first : undefined
  return (
    <div className="flex flex-col gap-5 px-7 py-6">
      <div className="flex items-center justify-between">
        <h3 className="text-[13px] font-semibold text-fg-muted">Usage</h3>
        <div className="inline-flex h-7 items-center rounded-[9px] bg-surface-2 p-0.5" role="radiogroup" aria-label="Time range">
          {RANGES.map((r) => (
            <button
              key={r.id}
              type="button"
              role="radio"
              aria-checked={range.id === r.id}
              onClick={() => setRange(r)}
              className={cn(
                'h-6 rounded-[7px] px-2.5 text-[11.5px] font-semibold tabular-nums transition-colors',
                range.id === r.id ? 'bg-surface-3 text-fg' : 'text-fg-muted hover:text-fg',
              )}
            >
              {r.label}
            </button>
          ))}
        </div>
      </div>
      <figure className="rounded-[18px] bg-surface-2/50 px-5 pt-4 pb-2">
        <figcaption className="flex items-baseline justify-between gap-3">
          <p className="text-[28px] leading-tight font-semibold tracking-tight tabular-nums">{bytes(latest ?? 0)}</p>
          {growth != null && Math.abs(growth) >= 1 << 20 && (
            <p className={cn('text-[12.5px] tabular-nums', growth > 0 ? 'text-fg-muted' : 'text-success')}>
              {growth > 0 ? '+' : '−'}
              {bytes(Math.abs(growth))} in {range.label}
            </p>
          )}
        </figcaption>
        {series.isError ? (
          <ErrorState message={errorMessage(series.error)} onRetry={() => void series.refetch()} />
        ) : !series.data ? (
          <Skeleton className="mt-3 h-[200px] w-full" />
        ) : (
          <TimeChart className="mt-2" height={220} times={series.data.times} format={(v) => bytes(v)} series={[{ id: volume.id, name: 'Used', slot: VOLUME_SLOT, values }]} />
        )}
      </figure>
      <DiskBar used={latest ?? 0} free={free} total={total} serverName={serverName} />
    </div>
  )
}

/** The server's disk the volume grows into: the volume's share, the rest in use, what is free. */
function DiskBar({ used, free, total, serverName }: { used: number; free?: number; total?: number; serverName?: string }) {
  if (!total || free == null) return null
  const others = Math.max(0, total - free - used)
  const pct = (n: number) => `${Math.max(0, Math.min(100, (n / total) * 100))}%`
  return (
    <div className="rounded-[18px] bg-surface-2/50 px-5 py-4">
      <div className="flex items-baseline justify-between gap-3">
        <p className="text-[13px] font-medium">{serverName ? `${serverName}'s disk` : "The server's disk"}</p>
        <p className="text-[12.5px] text-fg-muted tabular-nums">
          {bytes(free)} free of {bytes(total)}
        </p>
      </div>
      <div className="mt-3 flex h-2 overflow-hidden rounded-full bg-surface-3" aria-hidden>
        {/* A few pixels at least: a database of megabytes on a disk of terabytes is still there. */}
        <span className={cn('h-full bg-[var(--series-7)]', used > 0 && 'min-w-1')} style={{ width: pct(used) }} />
        <span className="h-full bg-fg-subtle/60" style={{ width: pct(others) }} />
      </div>
      <p className="mt-2.5 flex flex-wrap gap-x-4 gap-y-1 text-[12px] text-fg-muted">
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2 rounded-full bg-[var(--series-7)]" /> This volume
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2 rounded-full bg-fg-subtle/60" /> Everything else on the server
        </span>
      </p>
      <p className="mt-2 text-[12.5px] leading-relaxed text-fg-muted">
        A volume has no size of its own: it grows into the free space of its server&apos;s disk, and Servera warns when that runs low.
      </p>
    </div>
  )
}

function VolumeSettings({
  environment,
  node,
  volume,
  serverName,
  free,
  total,
  multi,
  onDeleted,
  onOpenService,
}: {
  environment: Environment
  node: CanvasService
  volume: Volume
  serverName?: string
  free?: number
  total?: number
  multi: boolean
  onDeleted: () => void
  onOpenService: () => void
}) {
  const qc = useQueryClient()
  const isOwner = useIsAdmin()
  const [confirm, setConfirm] = useState(false)
  const service = node.service
  // A database's data is its volume: removing it means removing the database.
  const needed = service.kind === 'database'
  const running = node.deployment?.status === 'active'
  const del = useMutation({
    mutationFn: () => api.deleteVolume(service.id, environment.id, volume.id),
    meta: { silent: true },
    onSuccess: () => {
      setConfirm(false)
      toast.success(`${volume.name} deleted`)
      void qc.invalidateQueries({ queryKey: keys.volumes(service.id, environment.id) })
      void qc.invalidateQueries({ queryKey: ['canvas'] })
      onDeleted()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  return (
    <div className="px-8 pt-8 pb-6">
      <div className="max-w-[720px]">
        <SettingsSection id="mount" title="Mount" icon={<FolderInput />}>
          <Setting title="Mount path" description={`Where ${service.name} sees this volume. Set when the volume was created.`}>
            <div className="flex items-center gap-3.5 rounded-[14px] bg-surface-2/60 px-4 py-3">
              <HardDrive className="size-[18px] shrink-0 text-fg-muted" aria-hidden />
              <div className="min-w-0 flex-1">
                <p className="truncate font-mono text-[14px]">{volume.mountPath}</p>
                <p className="mt-0.5 text-[12.5px] text-fg-muted">
                  in{' '}
                  <button type="button" onClick={onOpenService} className="text-fg hover:underline">
                    {service.name}
                  </button>{' '}
                  · created {relativeTime(volume.createdAt)}
                </p>
              </div>
            </div>
          </Setting>
        </SettingsSection>
        <SettingsSection id="server" title="Server" icon={<Server />}>
          <Setting
            title="Stored on"
            description={
              multi
                ? `A volume stays on its server. Moving ${service.name} to another server copies its data there, checked before it starts (Settings → Scale).`
                : 'The disk of the server Servera runs on.'
            }
          >
            <div className="flex items-center gap-3.5 rounded-[14px] bg-surface-2/60 px-4 py-3">
              <Server className="size-[18px] shrink-0 text-fg-muted" aria-hidden />
              <div className="min-w-0 flex-1">
                <p className="truncate text-[14px] font-medium">{serverName ?? 'This server'}</p>
                {total != null && free != null && (
                  <p className="mt-0.5 text-[12.5px] text-fg-muted tabular-nums">
                    {bytes(volume.usedBytes)} used by this volume · {bytes(free)} free of {bytes(total)}
                  </p>
                )}
              </div>
            </div>
          </Setting>
        </SettingsSection>
        <SettingsSection id="danger" title="Danger Zone" icon={<Trash2 />} danger last>
          <Setting
            title="Delete volume"
            description={needed ? undefined : `${service.name} loses everything on it. It must be stopped first.`}
          >
            {needed ? (
              <div className="flex items-start gap-3 rounded-[14px] bg-change-soft px-4 py-3 text-[13px] leading-relaxed">
                <Info className="mt-0.5 size-4 shrink-0 text-change" />
                <p>
                  {service.name} keeps its data on this volume and needs it. To remove the volume, delete the database (Settings → Danger
                  Zone); its backups stay where they are.
                </p>
              </div>
            ) : (
              <div>
                <Button
                  size="sm"
                  variant="danger"
                  icon={<Trash2 className="size-3.5" />}
                  disabled={!isOwner || running}
                  title={running ? `Stop ${service.name} first` : undefined}
                  onClick={() => setConfirm(true)}
                >
                  Delete Volume
                </Button>
                {running && <p className="mt-2 text-[12.5px] text-fg-muted">Stop {service.name} first: a running service keeps writing to it.</p>}
              </div>
            )}
          </Setting>
        </SettingsSection>
      </div>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={`Delete ${volume.name}?`}
        description={`Everything ${service.name} stored at ${volume.mountPath} goes with it. The next deploy starts without it.`}
        confirmLabel="Delete Volume"
        danger
        loading={del.isPending}
        onConfirm={() => del.mutate()}
      />
    </div>
  )
}
