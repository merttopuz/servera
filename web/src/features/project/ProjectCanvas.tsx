import {
  Background,
  BackgroundVariant,
  ControlButton,
  Controls,
  Handle,
  Position,
  ReactFlow,
  useNodesInitialized,
  useNodesState,
  useReactFlow,
  type EdgeTypes,
  type Node,
  type NodeProps,
  type NodeTypes,
} from '@xyflow/react'
import { CircleAlert, HardDrive, LayoutDashboard, Plus } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createContext, memo, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { ServiceIcon } from '@/components/ServiceIcon'
import { AttentionMark } from '@/features/service/Attention'
import { Button } from '@/components/ui/Button'
import { cn } from '@/lib/cn'
import { bytes, pluralize } from '@/lib/format'
import { useNodes, useUpdateService } from '@/lib/queries'
import { pendingChanges } from '@/lib/pending'
import { serviceStatusInfo } from '@/lib/status'
import type { CanvasService, Connection } from '@/lib/types'
import { layoutPositions, NODE_WIDTH } from './canvasLayout'
import { ConnectionEdge, type ConnectionEdgeType, type ConnectionState } from './ConnectionEdge'

/** nodeName is set only when the installation has more than one node. */
type ServiceNodeData = {
  item: CanvasService
  nodeName?: string
  dimmed: boolean
  linked: boolean
  /** Its volume is open in a sheet: the volume is outlined, not the card. */
  volumeOpen: boolean
}
type ServiceNodeType = Node<ServiceNodeData, 'service'>

/** The canvas's dot spacing; cards snap to it. */
const GRID = 20

export function ProjectCanvas({
  projectId,
  environmentId,
  services,
  connections,
  selectedId,
  onSelect,
  onOpenVolume,
  openVolumeId,
  onCreate,
}: {
  projectId: string
  environmentId: string
  services: CanvasService[]
  connections: Connection[]
  selectedId: string | undefined
  onSelect: (id: string | undefined) => void
  onOpenVolume: (id: string) => void
  openVolumeId?: string
  onCreate: () => void
}) {
  const [nodes, setNodes, onNodesChange] = useNodesState<ServiceNodeType>([])
  const update = useUpdateService(projectId)
  const positions = useMemo(() => layoutPositions(services), [services])
  const clusterNodes = useNodes(10_000)
  const nodeNames = useMemo(() => {
    const list = clusterNodes.data ?? []
    return list.length > 1 ? new Map(list.map((n) => [n.id, n.name])) : null
  }, [clusterNodes.data])

  const [hoveredId, setHoveredId] = useState<string | undefined>()
  const [refocus, setRefocus] = useState(0)
  // Opened with a service or volume selected (a link, a reload): that is what the view shows, so
  // the whole canvas is not fitted first, which would land after the centring and undo it.
  const [fitOnLoad] = useState(() => !selectedId)
  // The service whose connections are lit: the selected one, or the one under the pointer.
  const focusId = selectedId ?? hoveredId
  const neighbours = useMemo(() => {
    const set = new Set<string>()
    if (!selectedId) return set
    for (const c of connections) {
      if (c.from === selectedId) set.add(c.to)
      if (c.to === selectedId) set.add(c.from)
    }
    return set
  }, [connections, selectedId])
  const ids = useMemo(() => new Set(services.map((s) => s.service.id)), [services])
  const edges = useMemo<ConnectionEdgeType[]>(
    () =>
      connections
        .filter((c) => ids.has(c.from) && ids.has(c.to))
        .map((c) => {
          const touches = focusId !== undefined && (c.from === focusId || c.to === focusId)
          const state: ConnectionState = touches ? 'active' : selectedId ? 'faded' : 'idle'
          const from = services.find((s) => s.service.id === c.from)?.service.name ?? ''
          const to = services.find((s) => s.service.id === c.to)?.service.name ?? ''
          return {
            id: `${c.from}->${c.to}`,
            type: 'connection' as const,
            source: c.from,
            target: c.to,
            selectable: false,
            focusable: false,
            zIndex: touches ? 1 : 0,
            ariaLabel: `${from} uses ${to} (${c.keys.join(', ')})`,
            data: { keys: c.keys, state },
          }
        }),
    [connections, ids, focusId, selectedId, services],
  )

  // Merge fresh server data into the controlled nodes without disturbing a drag in progress.
  useEffect(() => {
    setNodes((prev) => {
      const byId = new Map(prev.map((n) => [n.id, n]))
      return services.map((item) => {
        const id = item.service.id
        const existing = byId.get(id)
        const serverPos = positions.get(id) ?? { x: 0, y: 0 }
        const keepLocal = existing && (existing.dragging || update.isPending)
        return {
          id,
          type: 'service' as const,
          position: keepLocal ? existing.position : serverPos,
          data: {
            item,
            nodeName: item.deployment?.nodeId ? nodeNames?.get(item.deployment.nodeId) : undefined,
            // A selected service's neighbours stay readable: the connection is the point.
            dimmed: !!selectedId && id !== selectedId && !neighbours.has(id),
            linked: !!selectedId && neighbours.has(id),
            volumeOpen: !!openVolumeId && item.volumes.some((v) => v.id === openVolumeId),
          },
          selected: id === selectedId,
          width: NODE_WIDTH,
          dragging: existing?.dragging,
        }
      })
    })
    // update.isPending intentionally omitted: it only guards against snapping back mid-save.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [services, positions, selectedId, neighbours, nodeNames, openVolumeId, setNodes])

  return (
    <OpenVolume.Provider value={onOpenVolume}>
    <div className="h-full w-full" aria-label="Project canvas">
      <ReactFlow<ServiceNodeType>
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        onNodeMouseEnter={(_e, n) => setHoveredId(n.id)}
        onNodeMouseLeave={() => setHoveredId(undefined)}
        onNodesChange={onNodesChange}
        onNodeClick={(_e, n) => {
          // A click on the open service brings it back to the centre after panning away.
          if (n.id === selectedId) setRefocus((r) => r + 1)
          onSelect(n.id)
        }}
        onPaneClick={() => onSelect(undefined)}
        onNodeDragStop={(_e, _n, dragged) => {
          // Persist the dragged cards, and pin any auto-placed cards where they are shown so
          // the client-side layout does not reshuffle them once the stack is broken up.
          const draggedIds = new Set(dragged.map((n) => n.id))
          const current = nodes.map((n) => (draggedIds.has(n.id) ? (dragged.find((d) => d.id === n.id) ?? n) : n))
          for (const n of current) {
            const x = Math.round(n.position.x)
            const y = Math.round(n.position.y)
            const svc = n.data.item.service
            if (svc.canvasX === x && svc.canvasY === y) continue
            update.mutate({ id: n.id, canvasX: x, canvasY: y })
          }
        }}
        nodesConnectable={false}
        // Cards move dot by dot (the background's 20 px grid), so they line up by themselves.
        snapToGrid
        snapGrid={[GRID, GRID]}
        elementsSelectable
        selectNodesOnDrag={false}
        fitView={fitOnLoad}
        fitViewOptions={{ maxZoom: 1, padding: 0.35 }}
        minZoom={0.25}
        maxZoom={1.75}
        deleteKeyCode={null}
      >
        <Background variant={BackgroundVariant.Dots} gap={GRID} size={1.4} color="var(--canvas-dot)" />
        <Controls showInteractive={false} position="bottom-left">
          {services.length > 1 && <ArrangeButton projectId={projectId} environmentId={environmentId} />}
        </Controls>
        <FocusSelected selectedId={selectedId} refocus={refocus} />
      </ReactFlow>
      {services.length === 0 && (
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-6">
          <div className="pointer-events-auto flex max-w-sm flex-col items-center px-8 py-10 text-center animate-rise">
            <h2 className="text-[22px] font-semibold">This project is empty</h2>
            <p className="mt-2 text-[15px] leading-relaxed text-fg-muted">
              Add an app from a Git repository or a container image, a database, or a bucket. It deploys as soon as you add it.
            </p>
            <Button variant="primary" className="mt-6" icon={<Plus className="size-4" />} onClick={onCreate}>
              Add to Project
            </Button>
          </div>
        </div>
      )}
    </div>
    </OpenVolume.Provider>
  )
}

/**
 * Selecting a service brings it to the centre of the space left of the inspector, a little
 * closer, the way a photo comes forward when you pick it (experience.md, "Inspector").
 */
/**
 * Lays the canvas out again from the connections (the layout an import uses): apps above what they
 * use, databases at the bottom. The cards glide to their places, and Undo puts them back.
 */
function ArrangeButton({ projectId, environmentId }: { projectId: string; environmentId: string }) {
  const qc = useQueryClient()
  const flow = useReactFlow<ServiceNodeType>()
  const glide = () => {
    const el = document.querySelector('.react-flow')
    el?.classList.add('canvas-gliding')
    setTimeout(() => el?.classList.remove('canvas-gliding'), 600)
  }
  const settle = async () => {
    glide()
    await qc.invalidateQueries({ queryKey: ['canvas', projectId] })
    requestAnimationFrame(() => void flow.fitView({ duration: 450, maxZoom: 1, padding: 0.35 }))
  }
  const arrange = useMutation({
    mutationFn: () => api.arrangeCanvas(projectId, environmentId),
    onSuccess: async ({ before }) => {
      await settle()
      toast.success('Arranged by connections', {
        action: {
          label: 'Undo',
          onClick: () =>
            void Promise.all(Object.entries(before).map(([id, p]) => api.updateService(id, { canvasX: p.x, canvasY: p.y }))).then(settle),
        },
      })
    },
  })
  return (
    <ControlButton
      onClick={() => arrange.mutate()}
      disabled={arrange.isPending}
      title="Arrange by connections"
      aria-label="Arrange by connections"
    >
      <LayoutDashboard />
    </ControlButton>
  )
}

function FocusSelected({ selectedId, refocus }: { selectedId: string | undefined; refocus: number }) {
  const flow = useReactFlow<ServiceNodeType>()
  // On a fresh load the cards are measured (and fitted to view) only after the first render:
  // wait for that, or a selection from the URL would stay hidden under the inspector.
  const ready = useNodesInitialized()
  // Centre a service once when it is selected, and again only when it is clicked again: the cards
  // are measured anew whenever the canvas refreshes, and following that brought the view back
  // while someone panned away to look at other services.
  const done = useRef<string | undefined>(undefined)
  useEffect(() => {
    if (!selectedId) done.current = undefined
  }, [selectedId])
  useEffect(() => {
    done.current = undefined
  }, [refocus])
  useEffect(() => {
    if (!selectedId || !ready || done.current === selectedId) return
    // Wait a frame for the inspector to mount so its edge is known.
    const id = requestAnimationFrame(() => {
      const node = flow.getNode(selectedId)
      const pane = document.querySelector('.react-flow')
      if (!node || !pane) return
      const paneRect = pane.getBoundingClientRect()
      const inspector = document.querySelector('[data-inspector]')
      const visibleRight = inspector ? inspector.getBoundingClientRect().left : paneRect.right
      const visibleWidth = Math.max(visibleRight - paneRect.left, 320)
      const zoom = Math.min(Math.max(flow.getZoom(), 1), 1.15)
      // Centre of the visible part, expressed as an offset from the pane's centre.
      const offset = (paneRect.width - visibleWidth) / 2 / zoom
      const cx = node.position.x + NODE_WIDTH / 2 + offset
      const cy = node.position.y + (node.measured?.height ?? 140) / 2
      // Marked here, once it moves: a frame cancelled by a re-measure must not count as done.
      done.current = selectedId
      void flow.setCenter(cx, cy, { zoom, duration: 520, ease: easeOutQuint })
    })
    return () => cancelAnimationFrame(id)
  }, [selectedId, ready, flow, refocus])
  return null
}

const easeOutQuint = (t: number) => 1 - Math.pow(1 - t, 5)

/** Opens a volume's sheet from the strip under its service's card. */
const OpenVolume = createContext<(id: string) => void>(() => {})

/** Seconds since a moment, ticking once a second while `on`. */
function useElapsed(since: string | null | undefined, on: boolean): string {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!on) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [on])
  if (!since || !on) return ''
  const s = Math.max(0, Math.floor((now - new Date(since).getTime()) / 1000))
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
}

/**
 * A service on the canvas (experience.md, "Canvas"): what it is called, where it answers, and
 * whether it is well. Everything else lives in the inspector. A database's volume hangs under
 * its card; unsaved-to-production changes turn the card blue.
 */
const ServiceNode = memo(function ServiceNode({ data, selected }: NodeProps<ServiceNodeType>) {
  const { item, dimmed, linked, volumeOpen } = data
  // With its volume open, the volume is what is selected: it carries the outline.
  const cardSelected = selected && !volumeOpen
  const openVolume = useContext(OpenVolume)
  const { service, config, deployment, domains, volumes } = item
  const status = serviceStatusInfo(deployment)
  const domain = domains[0]
  const volume = volumes[0]
  const failed = status.tone === 'danger'
  const busy = status.busy
  const pending = pendingChanges(item)
  const changed = pending.any && !busy
  const elapsed = useElapsed(deployment?.buildStartedAt ?? deployment?.createdAt, busy)
  const subtitle = domain?.hostname ?? (service.kind === 'app' && !config.source.type ? 'No source yet' : '')
  const tone = changed ? 'text-change' : failed ? 'text-danger' : busy ? 'text-warning' : status.tone === 'success' ? 'text-success' : 'text-fg-muted'
  // Amber, still: works, but something needs a person (a domain not pointing here, a variable
  // that does not resolve). In-progress amber pulses; this does not.
  const attention = item.attention ?? []
  return (
    <div
      role="button"
      aria-label={`${service.name}, ${status.label}${changed ? `, ${pluralize(pending.count, 'change')} to deploy` : ''}${attention.length ? `, ${pluralize(attention.length, 'item')} need attention` : ''}`}
      aria-pressed={selected}
      className={cn(
        'group/node relative rounded-[16px] transition-[opacity,transform,filter,box-shadow] duration-200 ease-out',
        // A translucent halo around the card (and its volume) while the pointer is on it.
        'hover:shadow-[0_0_0_8px_color-mix(in_srgb,var(--fg)_13%,transparent)]',
        selected && 'z-10 scale-[1.03]',
        dimmed && 'scale-[0.97] opacity-40 saturate-0',
      )}
      style={{ width: NODE_WIDTH }}
    >
      {/* Connections are drawn between the cards' sides (ConnectionEdge); React Flow only needs
          a handle of each kind to accept them. */}
      <Handle type="target" position={Position.Top} isConnectable={false} className="!pointer-events-none !opacity-0" />
      <Handle type="source" position={Position.Bottom} isConnectable={false} className="!pointer-events-none !opacity-0" />

      <div
        className={cn(
          'node-card relative z-[1] rounded-[16px] border px-5 pt-5 pb-[18px] transition-[background-color,border-color,box-shadow] duration-300',
          busy && 'node-busy',
          changed
            ? 'border-[color-mix(in_srgb,var(--change)_55%,transparent)] bg-[color-mix(in_srgb,var(--change)_9%,var(--surface))]'
            : failed
              ? 'border-[color-mix(in_srgb,var(--danger)_55%,transparent)] bg-surface'
              : 'border-border-strong bg-surface',
          cardSelected
            ? 'shadow-[0_0_0_1.5px_var(--accent),0_24px_60px_-18px_rgb(0_0_0/0.5)]'
            : selected
              ? 'shadow-[0_24px_60px_-18px_rgb(0_0_0/0.5)]'
              : linked
              ? 'shadow-[0_0_0_1px_color-mix(in_srgb,var(--fg)_30%,transparent),0_12px_30px_-14px_rgb(0_0_0/0.35)]'
              : 'shadow-[0_10px_30px_-16px_rgb(0_0_0/0.35)] group-hover/node:border-[color-mix(in_srgb,var(--fg)_22%,transparent)]',
        )}
      >
        {changed && (
          <span className="absolute top-3.5 right-3.5 rounded-[7px] bg-change px-2 py-[3px] text-[11px] font-semibold text-white">
            Edited
          </span>
        )}
        <div className="flex items-start gap-3.5 pr-12">
          <ServiceIcon
            service={service}
            source={config.source}
            className="mt-0.5 size-7 bg-transparent [&_img]:size-[28px] [&_svg]:size-[22px]"
          />
          <div className="min-w-0 flex-1">
            <p className="truncate text-[16px] leading-tight font-semibold">{service.name}</p>
            {subtitle && <p className="mt-1 truncate text-[13px] text-fg-muted">{subtitle}</p>}
          </div>
        </div>

        <p className={cn('mt-7 flex items-center gap-2.5 text-[13.5px] font-medium', tone)}>
          {changed ? (
            <>
              <CircleAlert className="size-[18px]" />
              {pluralize(pending.count, 'Change')}
            </>
          ) : (
            <>
              <span className="relative inline-flex size-[18px] items-center justify-center" aria-hidden>
                <span className={cn('absolute size-[14px] rounded-full opacity-25', toneBg(status.tone))} />
                <span className={cn('relative size-2 rounded-full', toneBg(status.tone), busy && 'animate-pulse-dot')} />
              </span>
              {status.label}
              {busy && elapsed && <span className="font-mono text-[12px] tabular-nums opacity-80">{elapsed}</span>}
            </>
          )}
          <span className="ml-auto" title={attention.map((a) => a.title).join('\n')}>
            <AttentionMark count={attention.length} />
          </span>
        </p>
        {failed && deployment?.statusDetail && (
          <p className="mt-2 line-clamp-2 text-[12px] leading-snug text-danger/90">{deployment.statusDetail}</p>
        )}
      </div>

      {volume && (
        // Opens the volume's own sheet; the card above opens the service.
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation()
            openVolume(volume.id)
          }}
          aria-pressed={volumeOpen}
          className={cn(
            'nodrag -mt-4 flex w-full cursor-pointer items-center gap-2.5 rounded-b-[16px] border border-t-0 px-5 pt-[26px] pb-3 text-left text-[13px] transition-[color,background-color,border-color,box-shadow] duration-200',
            volumeOpen
              ? 'border-[var(--accent)] bg-[color-mix(in_srgb,var(--fg)_7%,var(--bg))] text-fg shadow-[0_0_0_0.5px_var(--accent),0_18px_40px_-18px_rgb(0_0_0/0.5)]'
              : cn(
                  'text-fg-muted hover:text-fg',
                  changed ? 'border-[color-mix(in_srgb,var(--change)_35%,transparent)]' : 'border-border-strong',
                  'bg-[color-mix(in_srgb,var(--fg)_3%,var(--bg))] hover:bg-[color-mix(in_srgb,var(--fg)_6%,var(--bg))]',
                ),
          )}
          title={`Volume mounted at ${volume.mountPath}: open it`}
        >
          <HardDrive className="size-4 shrink-0" />
          <span className="min-w-0 flex-1 truncate">{volume.name}</span>
          {volume.usedBytes > 0 && <span className="font-mono text-[11.5px] tabular-nums">{bytes(volume.usedBytes, 0)}</span>}
        </button>
      )}
    </div>
  )
})

const toneBg = (tone: string) =>
  ({ success: 'bg-success', warning: 'bg-warning', danger: 'bg-danger' })[tone] ?? 'bg-fg-subtle'

const nodeTypes: NodeTypes = { service: ServiceNode as NodeTypes[string] }
const edgeTypes: EdgeTypes = { connection: ConnectionEdge as EdgeTypes[string] }
