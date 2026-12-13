import { RefreshCw } from 'lucide-react'
import { Component, lazy, Suspense, useState, type ReactNode } from 'react'
import { Button } from '@/components/ui/Button'
import { EmptyState } from '@/components/ui/EmptyState'
import { Spinner } from '@/components/ui/Spinner'
import { cn } from '@/lib/cn'
import type { ServicePanelContext } from './ServicePanel'
import type { TerminalMode, TerminalState } from './TerminalView'

// xterm.js is loaded only when the tab opens, so the dashboard's first load does not grow.
const TerminalView = lazy(() => import('./TerminalView'))

/**
 * A shell in the service's running container, on the exec WebSocket `servera ssh` uses. A database
 * also offers its own client (psql, mysql, valkey-cli, mongosh), which the server allows admins
 * only, as `servera connect` does.
 */
export function TerminalTab({ ctx }: { ctx: ServicePanelContext }) {
  const { service, deployment, replicas } = ctx.node
  const isDatabase = service.kind === 'database'
  const [mode, setMode] = useState<TerminalMode>(isDatabase ? 'db' : 'shell')
  const [replica, setReplica] = useState(0)
  const [session, setSession] = useState(0)
  const [state, setState] = useState<TerminalState>({ kind: 'connecting' })
  const count = Math.max(replicas?.length ?? 0, 1)
  // A replica that went away when the service scaled down: back to the first one.
  const shown = replica < count ? replica : 0

  if (!deployment || deployment.status !== 'active') {
    return (
      <EmptyState
        title="Nothing is running"
        description="A terminal opens in the service's running container. Deploy it first."
      />
    )
  }

  const reconnect = () => setSession((n) => n + 1)
  const ended = state.kind === 'ended' || state.kind === 'error'

  return (
    <div className="flex h-full flex-col gap-3 px-7 pt-4 pb-6">
      <div className="flex min-h-9 items-center gap-3">
        {isDatabase && (
          <Segmented
            label="Terminal kind"
            value={mode}
            options={[
              ['db', 'Database client'],
              ['shell', 'Shell'],
            ]}
            onChange={(m) => {
              setMode(m)
              reconnect()
            }}
          />
        )}
        {count > 1 && (
          <Segmented
            label="Replica"
            value={String(shown)}
            options={Array.from({ length: count }, (_, i) => [String(i), `Replica ${i + 1}`] as const)}
            onChange={(r) => {
              setReplica(Number(r))
              reconnect()
            }}
          />
        )}
        <p className="min-w-0 flex-1 truncate text-[13px] text-fg-muted" aria-live="polite">
          {state.kind === 'connecting' && 'Connecting…'}
          {state.kind === 'open' && (mode === 'db' ? 'Connected to the database client.' : 'Connected to the container.')}
          {state.kind === 'ended' &&
            (state.noShell ? 'This image has no shell.' : `Session ended${state.code !== undefined ? ` (exit code ${state.code})` : ''}.`)}
          {state.kind === 'error' && <span className="text-danger">{state.message}</span>}
        </p>
        <Button size="sm" variant={ended ? 'secondary' : 'ghost'} icon={<RefreshCw className="size-3.5" />} onClick={reconnect}>
          {ended ? 'Reconnect' : 'Restart'}
        </Button>
      </div>
      <div className="relative min-h-0 flex-1 overflow-hidden rounded-[14px] bg-bg-subtle p-3 shadow-[inset_0_0_0_1px_var(--border)]">
        <ChunkBoundary>
          <Suspense
            fallback={
              <div className="flex h-full items-center justify-center">
                <Spinner />
              </div>
            }
          >
            <TerminalView
              key={`${mode}-${shown}-${session}-${deployment.id}`}
              serviceId={service.id}
              environmentId={ctx.environment.id}
              mode={mode}
              replica={shown}
              onState={setState}
            />
          </Suspense>
        </ChunkBoundary>
      </div>
    </div>
  )
}

/**
 * The terminal is a separate file loaded when the tab opens; if that fails (offline, or the
 * dashboard was upgraded since the page loaded), say so instead of leaving the tab blank.
 */
class ChunkBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  render() {
    if (!this.state.failed) return this.props.children
    return (
      <div className="flex h-full items-center justify-center">
        <EmptyState
          title="The terminal could not load"
          description="Check your connection, or reload the page if Servera was upgraded since you opened it."
          action={
            <Button size="sm" variant="secondary" onClick={() => window.location.reload()}>
              Reload Page
            </Button>
          }
        />
      </div>
    )
  }
}

function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T
  options: ReadonlyArray<readonly [T, string]>
  onChange: (v: T) => void
}) {
  return (
    <div className="flex h-9 shrink-0 items-center rounded-[11px] bg-surface-2 p-0.5" role="tablist" aria-label={label}>
      {options.map(([id, text]) => (
        <button
          key={id}
          type="button"
          role="tab"
          aria-selected={value === id}
          onClick={() => value !== id && onChange(id)}
          className={cn(
            'h-8 rounded-[9px] px-3 text-[13px] font-medium transition-colors',
            value === id ? 'bg-surface-3 text-fg' : 'text-fg-muted hover:text-fg',
          )}
        >
          {text}
        </button>
      ))}
    </div>
  )
}
