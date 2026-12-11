import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Download, Eye, EyeOff, Plus, Search, Trash2 } from 'lucide-react'
import { useState, useSyncExternalStore } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/Button'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { DialogContent, DialogRoot } from '@/components/ui/Dialog'
import { CopyButton } from '@/components/ui/CopyButton'
import { ErrorState } from '@/components/ui/EmptyState'
import { IconButton } from '@/components/ui/IconButton'
import { SkeletonRows } from '@/components/ui/Skeleton'
import { api, errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { useIsAdmin, useVariables } from '@/lib/queries'
import type { DBExtension } from '@/lib/types'
import { Setting } from '../service/settings/primitives'
import type { ServicePanelContext } from '../service/ServicePanel'

const CREDENTIALS: Record<string, { user?: string; userDefault?: string; password: string; database?: string }> = {
  postgres: { user: 'POSTGRES_USER', password: 'POSTGRES_PASSWORD', database: 'POSTGRES_DB' },
  valkey: { userDefault: 'default', password: 'REDIS_PASSWORD' },
  redis: { userDefault: 'default', password: 'REDIS_PASSWORD' },
  mysql: { userDefault: 'root', password: 'MYSQL_ROOT_PASSWORD', database: 'MYSQL_DATABASE' },
  mariadb: { userDefault: 'root', password: 'MYSQL_ROOT_PASSWORD', database: 'MYSQL_DATABASE' },
  mongo: { user: 'MONGO_INITDB_ROOT_USERNAME', password: 'MONGO_INITDB_ROOT_PASSWORD' },
}

/** The credentials, from the database's own variables: shown, copied, never guessed. */
export function ConnectionSetting({ ctx }: { ctx: ServicePanelContext }) {
  const { service } = ctx.node
  const vars = useVariables(service.id, ctx.environment.id)
  const [shown, setShown] = useState(false)
  const spec = CREDENTIALS[service.template ?? '']
  if (!spec) return null
  const value = (k?: string) => vars.data?.variables.find((v) => v.key === k)?.value
  const user = spec.user ? value(spec.user) : spec.userDefault
  const password = value(spec.password)
  const database = value(spec.database)
  const field = (label: string, v: string | undefined, secret = false) => (
    <div className="min-w-0 flex-1">
      <p className="mb-1 text-[12px] text-fg-muted">{label}</p>
      <div className="flex h-9 items-center gap-1 rounded-[10px] bg-surface-2 pr-1 pl-3">
        <span className="min-w-0 flex-1 truncate font-mono text-[13px]">{v === undefined ? '—' : secret && !shown ? '•'.repeat(14) : v}</span>
        {secret && v && (
          <IconButton size="sm" label={shown ? 'Hide the password' : 'Show the password'} onClick={() => setShown((s) => !s)}>
            {shown ? <EyeOff className="size-3.5" /> : <Eye className="size-3.5" />}
          </IconButton>
        )}
        {v && <CopyButton value={v} label={`Copy the ${label.toLowerCase()}`} />}
      </div>
    </div>
  )
  return (
    <Setting title="Credentials" description="What apps connect with. Services in this project use them through references." keywords="username password user login">
      <div className="flex flex-wrap gap-3">
        {field('Username', user)}
        {field('Password', password, true)}
        {database !== undefined && field('Database', database)}
      </div>
    </Setting>
  )
}

/** The order categories are offered in; an image's other extensions come last, as Other. */
const CATEGORIES = [
  'AI & search',
  'Geography',
  'Time series & analytics',
  'Graph',
  'Jobs & partitions',
  'Monitoring & tuning',
  'Security',
  'Foreign data',
  'Languages & development',
  'Data types',
  'Other',
]

/**
 * Postgres extensions (ADR 0027): installed and waiting ones first, then every one the image ships,
 * by category and searchable. One that loads when PostgreSQL starts is a change to deploy; Servera
 * creates it once the deployment is live.
 */
/**
 * The add dialog of each database, kept outside the settings: installing an extension changes the
 * service's configuration, and the settings start over on a new configuration (to drop a draft the
 * server no longer has). The dialog stays open through that, with the extensions it installed.
 */
type PickerState = { open: boolean; added: string[]; q: string; category?: string }
const pickers = new Map<string, PickerState>()
const pickerListeners = new Set<() => void>()
function usePicker(id: string) {
  const state = useSyncExternalStore(
    (l) => {
      pickerListeners.add(l)
      return () => pickerListeners.delete(l)
    },
    () => pickers.get(id) ?? CLOSED,
  )
  const update = (next: PickerState) => {
    pickers.set(id, next)
    pickerListeners.forEach((l) => l())
  }
  return [state, update] as const
}
const CLOSED: PickerState = { open: false, added: [], q: '' }

/** Extensions most databases reach for first: listed before the rest when nothing is searched. */
const FEATURED = ['vector', 'postgis', 'pg_cron', 'timescaledb', 'pg_trgm', 'pgcrypto', 'uuid-ossp', 'pg_stat_statements']

export function ExtensionsSetting({ ctx }: { ctx: ServicePanelContext }) {
  const { service, deployment } = ctx.node
  const envId = ctx.environment.id
  const qc = useQueryClient()
  const isOwner = useIsAdmin()
  const running = deployment?.status === 'active'
  const key = ['service', service.id, envId, 'db', 'extensions']
  const exts = useQuery({ queryKey: key, queryFn: () => api.dbExtensions(service.id, envId), enabled: running })
  const [picker, setPicker] = usePicker(`${service.id}/${envId}`)
  const [remove, setRemove] = useState<DBExtension>()

  const set = useMutation({
    mutationFn: ({ name, install }: { name: string; install: boolean }) => api.dbSetExtension(service.id, envId, name, install),
    meta: { silent: true },
    onSuccess: (r, v) => {
      setRemove(undefined)
      if (r.pendingDeploy) {
        ctx.markPending()
        toast.info(`${v.name}: ${r.message}`)
      } else toast.success(`${v.name} ${v.install ? 'installed' : 'removed'}`)
      void qc.invalidateQueries({ queryKey: key })
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const list = exts.data ?? []
  const mine = list.filter((e) => e.installed || e.declared)
  const others = list.filter((e) => !e.installed && !e.declared)
  return (
    <Setting
      title="Extensions"
      description="Features PostgreSQL adds per database: pgvector, PostGIS, pg_cron, TimescaleDB and many more. Servera keeps the ones you install."
      keywords="extension install pgvector vector postgis timescaledb pg_cron cron pgcrypto uuid trigram"
      action={
        running &&
        isOwner &&
        exts.isSuccess && (
          <Button size="sm" variant="outline" icon={<Plus className="size-3.5" />} onClick={() => setPicker({ ...CLOSED, open: true })}>
            Add Extension
          </Button>
        )
      }
    >
      {!running ? (
        <p className="text-[13px] text-fg-muted">Start the database to manage its extensions.</p>
      ) : exts.isError ? (
        <ErrorState message={errorMessage(exts.error)} onRetry={() => void exts.refetch()} />
      ) : exts.isPending ? (
        <SkeletonRows rows={3} />
      ) : (
        <ul className="divide-y divide-border overflow-hidden rounded-[14px] bg-surface-2/60">
          {mine.map((e) => (
            <ExtensionRow
              key={e.name}
              e={e}
              action={
                isOwner &&
                e.name !== 'plpgsql' && (
                  <Button size="sm" variant="ghost" icon={<Trash2 className="size-3.5" />} onClick={() => setRemove(e)}>
                    Remove
                  </Button>
                )
              }
            />
          ))}
        </ul>
      )}
      <ExtensionPicker
        open={picker.open}
        onOpenChange={(open) => setPicker(open ? picker : CLOSED)}
        q={picker.q}
        onQ={(q) => setPicker({ ...picker, q })}
        category={picker.category}
        onCategory={(category) => setPicker({ ...picker, category })}
        available={[...others, ...mine.filter((e) => picker.added.includes(e.name))]}
        total={list.length}
        installing={set.isPending ? set.variables?.name : undefined}
        installed={new Set(mine.map((e) => e.name))}
        onInstall={(name) => {
          setPicker({ ...picker, added: [...picker.added, name] })
          set.mutate({ name, install: true })
        }}
      />
      <ConfirmDialog
        open={!!remove}
        onOpenChange={(o) => !o && setRemove(undefined)}
        title={`Remove ${remove?.name}?`}
        description={
          remove?.preload
            ? 'Its functions and types leave the database, and it stops loading at start with the next deploy. PostgreSQL refuses if a table still uses it.'
            : 'Its functions and types leave the database. PostgreSQL refuses if a table still uses them.'
        }
        confirmLabel="Remove"
        danger
        loading={set.isPending}
        onConfirm={() => remove && set.mutate({ name: remove.name, install: false })}
      />
    </Setting>
  )
}

function ExtensionRow({ e, action }: { e: DBExtension; action?: React.ReactNode }) {
  return (
    <li className="flex items-center gap-3 px-4 py-3">
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-baseline gap-x-2 text-[14px] font-medium">
          {e.name}
          <span className="text-[12px] font-normal text-fg-subtle">{e.installed ?? e.version}</span>
          {e.preload && <span className="text-[12px] font-normal text-fg-muted">Loads at start</span>}
          {e.declared && !e.installed && <span className="text-[12px] font-medium text-change">Waiting for a deploy</span>}
        </p>
        {e.comment && <p className="mt-0.5 truncate text-[12.5px] text-fg-muted">{e.comment}</p>}
      </div>
      {action}
    </li>
  )
}

/**
 * The extensions a database can add, in a dialog of their own: a search, the categories down the
 * side, and the list. It stays open while extensions install, so several can be added in a row.
 */
function ExtensionPicker({
  open,
  onOpenChange,
  q,
  onQ,
  category,
  onCategory,
  available,
  total,
  installed,
  installing,
  onInstall,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  q: string
  onQ: (q: string) => void
  category?: string
  onCategory: (c?: string) => void
  available: DBExtension[]
  total: number
  installed: Set<string>
  installing?: string
  onInstall: (name: string) => void
}) {
  // Installed from this dialog stay in the list, marked, instead of jumping out of it.
  const pool = available
  const query = q.trim().toLowerCase()
  // A search matches names, descriptions and categories ("geo" finds Geography); the categories
  // count what it found.
  const found = pool.filter(
    (e) => !query || e.name.includes(query) || (e.comment ?? '').toLowerCase().includes(query) || e.category.toLowerCase().includes(query),
  )
  const categories = CATEGORIES.filter((c) => pool.some((e) => e.category === c))
  const matches = found.filter((e) => !category || e.category === category)
  const featured = !query && !category ? FEATURED.map((n) => matches.find((e) => e.name === n)).filter((e) => !!e) : []
  const rest = matches
    .filter((e) => !featured.includes(e))
    .sort((a, b) => CATEGORIES.indexOf(a.category) - CATEGORIES.indexOf(b.category) || a.name.localeCompare(b.name))
  const action = (e: DBExtension) =>
    installed.has(e.name) ? (
      <span className="flex items-center gap-1.5 px-2 text-[12.5px] font-medium text-success">
        <Check className="size-3.5" /> Installed
      </span>
    ) : (
      <Button
        size="sm"
        variant="outline"
        icon={<Download className="size-3.5" />}
        loading={installing === e.name}
        disabled={!!installing && installing !== e.name}
        onClick={() => onInstall(e.name)}
      >
        Install
      </Button>
    )
  return (
    <DialogRoot open={open} onOpenChange={onOpenChange}>
      <DialogContent size="xl" title="Add an extension" description={`${total} extensions this image ships. One click installs one in this database.`}>
        <label className="relative mb-4 block">
          <Search className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-fg-subtle" aria-hidden />
          <input
            autoFocus
            value={q}
            onChange={(e) => onQ(e.target.value)}
            placeholder="Find an extension: vector, geo, cron, uuid…"
            aria-label="Find an extension"
            className="h-11 w-full rounded-[12px] bg-surface-2 pr-3 pl-10 text-[14px] outline-none placeholder:text-fg-subtle focus:ring-2 focus:ring-accent/30"
          />
        </label>
        <div className="flex h-[min(56vh,520px)] gap-4">
          <nav aria-label="Categories" className="flex w-52 shrink-0 flex-col gap-0.5 overflow-y-auto">
            {[undefined, ...categories].map((c) => {
              const n = c ? found.filter((e) => e.category === c).length : found.length
              return (
                <button
                  key={c ?? 'all'}
                  type="button"
                  aria-pressed={category === c}
                  onClick={() => onCategory(c)}
                  className={cn(
                    'flex items-center justify-between gap-2 rounded-[8px] px-2.5 py-1.5 text-left text-[13px] transition-colors',
                    category === c ? 'bg-surface-3 font-medium text-fg' : 'text-fg-muted hover:bg-surface-2 hover:text-fg',
                    n === 0 && category !== c && 'opacity-45',
                  )}
                >
                  <span className="truncate">{c ?? 'All'}</span>
                  <span className="text-[11.5px] text-fg-subtle tabular-nums">{n}</span>
                </button>
              )
            })}
          </nav>
          <div className="min-w-0 flex-1 overflow-y-auto rounded-[14px] bg-surface-2/60">
            {featured.length > 0 && (
              <>
                <p className="px-4 pt-3 pb-1 text-[11.5px] font-medium tracking-wide text-fg-subtle uppercase">Popular</p>
                <ul className="divide-y divide-border">
                  {featured.map((e) => (
                    <ExtensionRow key={e.name} e={e} action={action(e)} />
                  ))}
                </ul>
                <p className="border-t border-border px-4 pt-3 pb-1 text-[11.5px] font-medium tracking-wide text-fg-subtle uppercase">
                  Everything else
                </p>
              </>
            )}
            <ul className="divide-y divide-border">
              {rest.map((e) => (
                <ExtensionRow key={e.name} e={e} action={action(e)} />
              ))}
            </ul>
            {matches.length === 0 && <p className="px-4 py-10 text-center text-[13px] text-fg-muted">No extension matches “{q}”.</p>}
          </div>
        </div>
      </DialogContent>
    </DialogRoot>
  )
}
