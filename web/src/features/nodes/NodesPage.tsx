import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Ban, ChevronRight, CircleCheck, Ellipsis, KeyRound, Plus, Server, Trash2, TriangleAlert, Truck } from 'lucide-react'
import { useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/Button'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { DialogContent, DialogFooter, DialogRoot } from '@/components/ui/Dialog'
import { EmptyState, ErrorState } from '@/components/ui/EmptyState'
import { IconButton } from '@/components/ui/IconButton'
import { MenuContent, MenuItem, MenuRoot, MenuSeparator, MenuTrigger } from '@/components/ui/Menu'
import { Skeleton } from '@/components/ui/Skeleton'
import { api, errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { bytes, pluralize, relativeTime } from '@/lib/format'
import { keys, useIsAdmin, useNodes } from '@/lib/queries'
import type { ClusterNode, DrainResult, NodeJoin, StorageHealth } from '@/lib/types'
import { TimeChart } from '../observability/TimeChart'
import { AddNodeDialog, JoinCommand } from './AddNodeDialog'

/** Problems first (offline, waiting to join, not taking services), then by name. */
function rank(n: ClusterNode) {
  return n.status === 'pending' ? 1 : !n.online ? 0 : !n.schedulable ? 2 : 3
}

function usage(n: ClusterNode) {
  const c = n.capacity ?? {}
  const diskUsed = c.diskBytes != null && c.diskFree != null ? c.diskBytes - c.diskFree : undefined
  return {
    cpuPct: c.cpuPercent,
    memPct: c.memoryUsed != null && c.memoryBytes ? (c.memoryUsed / c.memoryBytes) * 100 : undefined,
    diskPct: diskUsed != null && c.diskBytes ? (diskUsed / c.diskBytes) * 100 : undefined,
    diskUsed,
  }
}

/**
 * Servers (experience.md, "Servers"): the fleet in one line and four meters, then one aligned
 * meter row per server (dataviz: a meter list), problems first; a row opens its details.
 */
export function NodesPage() {
  const nodes = useNodes()
  const isOwner = useIsAdmin()
  const [adding, setAdding] = useState(false)
  const [open, setOpen] = useState<string | null>(null)
  const list = [...(nodes.data ?? [])].sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name))
  const live = list.filter((n) => n.online)
  const sum = (f: (n: ClusterNode) => number | undefined) => live.reduce((t, n) => t + (f(n) ?? 0), 0)
  const cores = sum((n) => n.capacity?.cpus)
  const cpuUsed = sum((n) => ((n.capacity?.cpuPercent ?? 0) / 100) * (n.capacity?.cpus ?? 0))
  const mem = sum((n) => n.capacity?.memoryBytes)
  const memUsed = sum((n) => n.capacity?.memoryUsed)
  const disk = sum((n) => n.capacity?.diskBytes)
  const diskUsed = sum((n) => usage(n).diskUsed)
  const workloads = list.reduce((t, n) => t + n.workloads, 0)

  // Servers are the installation's: someone else who follows a link here is told whose they are.
  if (!isOwner) {
    return (
      <div className="mx-auto max-w-[1240px] px-10 pt-16">
        <EmptyState icon={<Server />} title="Servers" description="The installation's administrator manages its servers. Your projects run on them as before." />
      </div>
    )
  }

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-[1240px] px-10 pt-8 pb-24">
        <h1 className="sr-only">Servers</h1>
        <div className="mb-8 flex min-h-9 items-center gap-4">
          <p className="flex-1 text-[13.5px] text-fg-muted">
            {nodes.data && (
              <>
                <span className="font-medium text-fg">
                  {live.length} of {list.length}
                </span>{' '}
                {list.length === 1 ? 'server' : 'servers'} online · joined by an encrypted private network · new services go
                where memory is freest
              </>
            )}
          </p>
          {isOwner && (
            <Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setAdding(true)}>
              Add Server
            </Button>
          )}
        </div>

        {nodes.isPending ? (
          <div className="flex flex-col gap-4" role="status" aria-label="Loading servers">
            <Skeleton className="h-28 rounded-[18px]" />
            <Skeleton className="h-48 rounded-[18px]" />
          </div>
        ) : nodes.isError ? (
          <ErrorState message={errorMessage(nodes.error)} onRetry={() => void nodes.refetch()} />
        ) : list.length === 0 ? (
          <EmptyState
            icon={<Server className="size-5" />}
            title="No servers yet"
            description="Add a server and run the command it shows on a fresh Ubuntu machine."
            action={isOwner ? <Button variant="primary" onClick={() => setAdding(true)}>Add Server</Button> : undefined}
          />
        ) : (
          <>
            <dl className="mb-10 grid grid-cols-4 gap-4">
              <FleetTile
                label="CPU"
                value={cores ? `${Math.round((cpuUsed / cores) * 100)}%` : '—'}
                pct={cores ? (cpuUsed / cores) * 100 : undefined}
                caption={`of ${cores} vCPU`}
              />
              <FleetTile label="Memory" value={bytes(memUsed)} pct={mem ? (memUsed / mem) * 100 : undefined} caption={`of ${bytes(mem)}`} />
              <FleetTile label="Disk" value={bytes(diskUsed)} pct={disk ? (diskUsed / disk) * 100 : undefined} caption={`of ${bytes(disk)}`} />
              <FleetTile label="Workloads" value={String(workloads)} caption={`on ${pluralize(live.length, 'server')}`} />
            </dl>

            <div className="overflow-hidden rounded-[20px] bg-surface-2/50 shadow-[inset_0_0_0_1px_var(--border)]">
              <div className={cn('grid items-center gap-6 border-b border-border px-5 py-3 text-[12px] font-medium text-fg-subtle', ROW)}>
                <span className="pl-7">Server</span>
                <span>CPU</span>
                <span>Memory</span>
                <span>Disk</span>
                <span className="text-right">Workloads</span>
                <span />
              </div>
              <ul className="divide-y divide-border">
                {list.map((n) => (
                  <NodeRow
                    key={n.id}
                    node={n}
                    canManage={isOwner}
                    open={open === n.id}
                    onToggle={() => setOpen((o) => (o === n.id ? null : n.id))}
                  />
                ))}
              </ul>
            </div>
          </>
        )}
      </div>
      <AddNodeDialog open={adding} onOpenChange={setAdding} />
    </div>
  )
}

const ROW = 'grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_5.5rem_2.25rem]'

function FleetTile({ label, value, pct, caption }: { label: string; value: string; pct?: number; caption: string }) {
  return (
    <div className="rounded-[18px] bg-surface-2/50 px-5 py-4 shadow-[inset_0_0_0_1px_var(--border)]">
      <dt className="text-[13px] font-medium text-fg-muted">{label}</dt>
      <dd className="mt-1.5 flex items-baseline gap-2">
        <span className="text-[26px] leading-none font-semibold tracking-tight tabular-nums">{value}</span>
        <span className="truncate text-[12.5px] text-fg-subtle">{caption}</span>
      </dd>
      {pct != null ? <Meter pct={pct} label={label} className="mt-3.5" /> : <div className="mt-3.5 h-1.5" />}
    </div>
  )
}

/** A ratio against its limit: a neutral bar, red only past 90 % (and then the figure says so too). */
function Meter({ pct, label, className }: { pct: number; label: string; className?: string }) {
  const v = Math.max(0, Math.min(100, pct))
  return (
    <div
      className={cn('h-1.5 overflow-hidden rounded-full bg-surface-3', className)}
      role="meter"
      aria-label={`${label} used`}
      aria-valuenow={Math.round(v)}
      aria-valuemin={0}
      aria-valuemax={100}
    >
      <div
        className={cn('h-full rounded-full transition-[width] duration-500', v > 90 ? 'bg-danger' : 'bg-fg/80')}
        style={{ width: `${Math.max(v, 1.5)}%` }}
      />
    </div>
  )
}

function MeterCell({ pct, figure, label }: { pct?: number; figure: string; label: string }) {
  return (
    <div className="min-w-0">
      <div className="mb-1.5 flex items-baseline justify-between gap-2 text-[12.5px]">
        <span className={cn('font-medium tabular-nums', pct != null && pct > 90 && 'text-danger')}>
          {pct != null ? `${Math.round(pct)}%` : '—'}
        </span>
        <span className="truncate text-fg-subtle">{figure}</span>
      </div>
      {pct != null ? <Meter pct={pct} label={label} /> : <div className="h-1.5 rounded-full bg-surface-3/60" />}
    </div>
  )
}

/** The disks in a few words: problems first, otherwise what is healthy. Null without data. */
function storageSummary(h: StorageHealth | undefined): { text: string; problem: boolean } | null {
  if (!h) return null
  const arrays = h.arrays ?? []
  const disks = h.disks ?? []
  const degraded = arrays.filter((a) => a.active < a.devices)
  const failing = disks.filter((d) => !d.passed || d.problem)
  if (degraded.length || failing.length) {
    const parts = [
      ...degraded.map((a) => `${a.name} degraded (${a.active} of ${a.devices} disks${a.sync ? `, ${a.sync}` : ''})`),
      ...failing.map((d) => `${d.device}: ${d.problem || 'failing'}`),
    ]
    return { text: parts.join(' · '), problem: true }
  }
  const raid = arrays.filter((a) => a.level.startsWith('raid') && a.level !== 'raid0')
  const parts = []
  if (raid.length) parts.push(`${raid[0].level.toUpperCase().replace('RAID', 'RAID ')} healthy`)
  if (disks.length) {
    const wear = Math.max(...disks.map((d) => d.wearPercent ?? 0))
    parts.push(`${disks.length} ${disks.length === 1 ? 'disk' : 'disks'} OK${wear ? `, ${wear}% worn` : ''}`)
  }
  return parts.length ? { text: parts.join(' · '), problem: false } : null
}

function NodeRow({ node, canManage, open, onToggle }: { node: ClusterNode; canManage: boolean; open: boolean; onToggle: () => void }) {
  const c = node.capacity ?? {}
  const u = usage(node)
  const pending = node.status === 'pending'
  const disks = storageSummary(c.storage)
  const state = pending ? 'Waiting to join' : !node.online ? 'Offline' : !node.schedulable ? 'Not taking new services' : 'Online'
  const dot = pending ? 'bg-fg-subtle animate-pulse-dot' : !node.online ? 'bg-danger' : !node.schedulable ? 'bg-warning' : 'bg-success'
  return (
    <li>
      <div className={cn('grid items-center gap-6 px-5 py-4 transition-colors hover:bg-surface-3/30', ROW, open && 'bg-surface-3/30')}>
        <button type="button" onClick={onToggle} aria-expanded={open} className="flex min-w-0 items-center gap-3 text-left">
          <ChevronRight className={cn('size-4 shrink-0 text-fg-subtle transition-transform duration-200', open && 'rotate-90')} />
          <span className={cn('size-2 shrink-0 rounded-full', dot)} aria-hidden />
          <span className="min-w-0">
            <span className="block truncate text-[14.5px] font-semibold">{node.name}</span>
            <span className={cn('block truncate text-[12px]', !node.online && !pending ? 'text-danger' : 'text-fg-muted')}>
              {state}
              {node.meshIndex != null && <span className="text-fg-subtle"> · 10.127.0.{node.meshIndex}</span>}
              {disks?.problem && <span className="text-warning"> · Disk problem</span>}
            </span>
          </span>
        </button>
        <MeterCell label="CPU" pct={u.cpuPct} figure={c.cpus ? `${c.cpus} vCPU` : ''} />
        <MeterCell label="Memory" pct={u.memPct} figure={c.memoryBytes ? bytes(c.memoryBytes) : ''} />
        <MeterCell label="Disk" pct={u.diskPct} figure={c.diskBytes ? bytes(c.diskBytes) : ''} />
        <span className="text-right text-[14px] font-medium tabular-nums">{node.workloads}</span>
        <span className="flex justify-end">{canManage && <NodeActions node={node} />}</span>
      </div>
      {open && <NodeDetails node={node} />}
    </li>
  )
}

function NodeDetails({ node }: { node: ClusterNode }) {
  const c = node.capacity ?? {}
  const disks = storageSummary(c.storage)
  const facts: Array<[string, ReactNode]> = [
    ['Mesh address', node.meshIndex != null ? <span className="font-mono">10.127.0.{node.meshIndex}</span> : '—'],
    ['Endpoint', node.meshEndpoint ? <span className="font-mono">{node.meshEndpoint}</span> : '—'],
    ['System', [c.os, c.arch].filter(Boolean).join(' · ') || '—'],
    ['Docker', c.docker || '—'],
    ['Agent', node.version || 'unknown'],
    ['Load (1 min)', c.load1 != null ? c.load1.toFixed(2) : '—'],
    ...(disks
      ? [
          [
            'Disks',
            <span key="disks" className={cn(disks.problem && 'text-warning')} title={c.storage?.smartCheckedAt ? `SMART checked ${relativeTime(c.storage.smartCheckedAt)}` : undefined}>
              {disks.text}
            </span>,
          ] as [string, ReactNode],
        ]
      : []),
    ['Last seen', relativeTime(node.lastSeenAt)],
    ['Joined', relativeTime(node.createdAt)],
  ]
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.6fr)] gap-10 border-t border-border bg-bg/40 py-6 pr-6 pl-12 animate-fade-in">
      <dl className="grid grid-cols-[auto_1fr] content-start gap-x-6 gap-y-2.5 text-[13px]">
        {facts.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-fg-muted">{k}</dt>
            <dd className="min-w-0 truncate">{v}</dd>
          </div>
        ))}
      </dl>
      {node.status !== 'pending' && <NodeHistory nodeId={node.id} />}
    </div>
  )
}

type Dialog = 'drain' | 'remove' | 'token' | null

function NodeActions({ node }: { node: ClusterNode }) {
  const qc = useQueryClient()
  const [dialog, setDialog] = useState<Dialog>(null)
  const [drained, setDrained] = useState<DrainResult | null>(null)
  const [join, setJoin] = useState<NodeJoin | null>(null)
  const openingDialog = useRef(false)
  const refresh = () => void qc.invalidateQueries({ queryKey: keys.nodes })
  const open = (d: Dialog) => {
    openingDialog.current = true
    setDialog(d)
  }

  const cordon = useMutation({
    mutationFn: (schedulable: boolean) => api.updateNode(node.id, { schedulable }),
    onSuccess: (n) => {
      toast.success(n.schedulable ? `${n.name} accepts new services again` : `${n.name} cordoned`)
      refresh()
    },
  })
  const drain = useMutation({
    mutationFn: () => api.drainNode(node.id),
    // The dialog shows a failure itself.
    meta: { silent: true },
    onSuccess: (res) => {
      setDrained(res)
      refresh()
      void qc.invalidateQueries({ queryKey: keys.allCanvases })
    },
  })
  const token = useMutation({
    mutationFn: () => api.rotateNodeToken(node.id),
    // The dialog shows a failure itself.
    meta: { silent: true },
    onSuccess: (res) => setJoin(res),
  })
  const remove = useMutation({
    mutationFn: () => api.deleteNode(node.id),
    // The dialog shows a failure itself.
    meta: { silent: true },
    onSuccess: () => {
      setDialog(null)
      toast.success(`${node.name} removed`)
      refresh()
    },
  })
  const close = () => {
    setDialog(null)
    setDrained(null)
    setJoin(null)
    drain.reset()
    token.reset()
    remove.reset()
  }

  return (
    <>
      <MenuRoot>
        <MenuTrigger asChild>
          <IconButton label={`Actions for ${node.name}`} tooltip={false}>
            <Ellipsis className="size-4" />
          </IconButton>
        </MenuTrigger>
        <MenuContent
          onCloseAutoFocus={(e) => {
            if (openingDialog.current) e.preventDefault()
            openingDialog.current = false
          }}
        >
          {node.schedulable ? (
            <MenuItem icon={<Ban />} onSelect={() => cordon.mutate(false)}>
              Stop Taking New Services
            </MenuItem>
          ) : (
            <MenuItem icon={<CircleCheck />} onSelect={() => cordon.mutate(true)}>
              Take New Services
            </MenuItem>
          )}
          <MenuItem icon={<Truck />} onSelect={() => open('drain')}>
            Move Services Away…
          </MenuItem>
          <MenuItem icon={<KeyRound />} onSelect={() => open('token')}>
            New Join Token…
          </MenuItem>
          <MenuSeparator />
          <MenuItem icon={<Trash2 />} danger onSelect={() => open('remove')}>
            Remove Server…
          </MenuItem>
        </MenuContent>
      </MenuRoot>

      {/* Drain: confirm, then show what happened. */}
      {drained ? (
        <DialogRoot open={dialog === 'drain'} onOpenChange={(o) => !o && close()}>
          <DialogContent title={`Services moved away from ${node.name}`} description="It takes no new services until you allow it again." size="lg">
            <DrainSummary result={drained} />
            <DialogFooter>
              <Button variant="primary" onClick={close}>
                Done
              </Button>
            </DialogFooter>
          </DialogContent>
        </DialogRoot>
      ) : (
        <ConfirmDialog
          open={dialog === 'drain'}
          onOpenChange={(o) => !o && close()}
          title={`Move services away from ${node.name}?`}
          description="It stops taking new services. Services without volumes are redeployed on other servers; services with volumes stay and are moved one by one from their Settings, so their data is copied safely."
          confirmLabel="Move Services"
          loading={drain.isPending}
          onConfirm={() => drain.mutate()}
        >
          {drain.error && <ErrorState message={errorMessage(drain.error)} />}
        </ConfirmDialog>
      )}

      {/* New join token: confirm, then show the command once. */}
      {join ? (
        <DialogRoot open={dialog === 'token'} onOpenChange={(o) => !o && close()}>
          <DialogContent title={`New join command for ${node.name}`} size="xl">
            <JoinCommand join={join} />
            <DialogFooter>
              <Button variant="primary" onClick={close}>
                Done
              </Button>
            </DialogFooter>
          </DialogContent>
        </DialogRoot>
      ) : (
        <ConfirmDialog
          open={dialog === 'token'}
          onOpenChange={(o) => !o && close()}
          title={`New join token for ${node.name}?`}
          description="Use this after reinstalling the server. The current token stops working at once and the agent on the old installation is disconnected."
          confirmLabel="Issue New Token"
          loading={token.isPending}
          onConfirm={() => token.mutate()}
        >
          {token.error && <ErrorState message={errorMessage(token.error)} />}
        </ConfirmDialog>
      )}

      <ConfirmDialog
        open={dialog === 'remove'}
        onOpenChange={(o) => !o && close()}
        title={`Remove ${node.name}?`}
        description="It leaves the installation and its token stops working. A server that still runs services or holds volumes cannot be removed: move its services away and its databases first."
        confirmLabel="Remove Server"
        confirmText={node.name}
        danger
        loading={remove.isPending}
        onConfirm={() => remove.mutate()}
      >
        {remove.error && <ErrorState message={errorMessage(remove.error)} />}
      </ConfirmDialog>
    </>
  )
}

function DrainSummary({ result }: { result: DrainResult }) {
  return (
    <div className="flex flex-col gap-3 text-[13px]">
      <div>
        <p className="font-medium">Redeployed on other servers</p>
        {result.moved.length ? (
          <ul className="mt-1 list-disc pl-5 text-fg-muted">
            {result.moved.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        ) : (
          <p className="mt-1 text-fg-muted">No stateless services were running here.</p>
        )}
      </div>
      {result.needsVolumeMove.length > 0 && (
        <div className="rounded-lg bg-warning-soft px-3 py-2.5">
          <p className="flex items-center gap-1.5 font-medium text-warning">
            <TriangleAlert className="size-3.5" /> Still here (they have volumes)
          </p>
          <ul className="mt-1 list-disc pl-5 text-fg-muted">
            {result.needsVolumeMove.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
          <p className="mt-1.5 text-xs text-fg-muted">Open each service → Settings → Scale → Server → Move to copy its volume to another server.</p>
        </div>
      )}
    </div>
  )
}

/** The last 24 hours of CPU, memory and disk as one chart: same unit (%), one axis. */
function NodeHistory({ nodeId }: { nodeId: string }) {
  const history = useQuery({ queryKey: keys.nodeMetrics(nodeId, '24h'), queryFn: () => api.nodeMetrics(nodeId, '24h'), refetchInterval: 60_000 })
  const pts = history.data?.points ?? []
  const pct = (used: number, total: number) => (total ? (used / total) * 100 : null)
  return (
    <figure className="min-w-0">
      <figcaption className="mb-2 text-[12.5px] font-medium text-fg-muted">Last 24 hours</figcaption>
      <TimeChart
        height={170}
        times={pts.map((p) => p.ts)}
        format={(v) => `${Math.round(v)}%`}
        series={[
          { id: 'cpu', name: 'CPU', slot: 0, values: pts.map((p) => p.cpuPercent) },
          { id: 'mem', name: 'Memory', slot: 1, values: pts.map((p) => pct(p.memoryBytes, p.memoryTotal)) },
          { id: 'disk', name: 'Disk', slot: 2, values: pts.map((p) => (p.diskTotal ? pct(p.diskTotal - (p.diskFree ?? 0), p.diskTotal) : null)) },
        ]}
      />
    </figure>
  )
}
