import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, CircleCheck, CircleDashed, Clock, Globe, RefreshCw, Trash2, TriangleAlert } from 'lucide-react'
import { useState } from 'react'
import { CopyButton } from '@/components/ui/CopyButton'
import { CopyInline } from '@/components/ui/CopyField'
import { DrawnCheck } from '@/components/ui/DoneButton'
import { IconButton } from '@/components/ui/IconButton'
import { api, errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { domainState } from '@/lib/domainState'
import { relativeTime } from '@/lib/format'
import { useFlash } from '@/lib/motion'
import { keys, useIsAdmin } from '@/lib/queries'
import { CloudflareDomain, ConnectCloudflareHint } from './CloudflareDomain'
import type { Domain } from '@/lib/types'

const toneText = { success: 'text-success', warning: 'text-warning', danger: 'text-danger', neutral: 'text-fg-muted', info: 'text-fg-muted' }

function StateIcon({ d }: { d: Domain }) {
  const s = d.dns?.state
  if (s === 'live') return <CircleCheck className="size-4 shrink-0 text-success" />
  if (s === 'local') return <Globe className="size-4 shrink-0 text-fg-muted" />
  if (s === 'ready') return <Clock className="size-4 shrink-0 text-warning" />
  if (s === 'unchecked' || !s) return <CircleDashed className="size-4 shrink-0 animate-spin text-fg-subtle [animation-duration:2.4s]" />
  return <TriangleAlert className={cn('size-4 shrink-0', s === 'error' ? 'text-danger' : 'text-warning')} />
}

/**
 * One public domain: its state in words, and until it is live, what was found and the record
 * to create, with Check Again. A live custom domain shows when its certificate runs out.
 */
export function DomainRow({ d, serviceId, envId, onRemove }: { d: Domain; serviceId: string; envId: string; onRemove: () => void }) {
  const qc = useQueryClient()
  const state = domainState(d)
  const needsWork = d.kind === 'custom' && d.dns && !['live', 'local', 'unchecked'].includes(d.dns.state)
  const isOwner = useIsAdmin()
  const cloudflare = useQuery({ queryKey: keys.cloudflare, queryFn: api.cloudflare, enabled: isOwner && d.kind === 'custom', staleTime: 5 * 60_000 })
  const showCloudflare = isOwner && (!!d.cloudflare || (needsWork && !!d.cloudflareZone))
  const [open, setOpen] = useState(false)
  const [checked, flashChecked] = useFlash()
  const replace = (fresh: Domain) =>
    qc.setQueryData<Domain[]>(keys.domains(serviceId, envId), (list) => list?.map((x) => (x.id === fresh.id ? fresh : x)))
  const recheck = useMutation({
    mutationFn: () => api.recheckDomain(d.id),
    onSuccess: (fresh) => {
      replace(fresh)
      flashChecked()
    },
  })
  const href = `${d.hostname.endsWith('.localhost') ? 'http' : 'https'}://${d.hostname}`
  const meta = [d.kind === 'generated' ? 'Generated' : 'Custom', d.targetPort ? `port ${d.targetPort}` : ''].filter(Boolean).join(' · ')

  return (
    <li className="group">
      <div className="flex items-center gap-3 py-2.5 pr-2 pl-4">
        <StateIcon d={d} />
        <div className="min-w-0 flex-1">
          <a href={href} target="_blank" rel="noreferrer noopener" className="block truncate text-[14px] hover:underline">
            {d.hostname}
          </a>
          <span className="text-[12px] text-fg-muted">
            {meta}
            {d.dns?.state !== 'local' && <span className={toneText[state.tone]}> · {state.label}</span>}
            {d.dns?.state === 'live' && d.dns.certExpiresAt && (
              <span className="text-fg-subtle"> · certificate until {new Date(d.dns.certExpiresAt).toLocaleDateString()}</span>
            )}
          </span>
        </div>
        {(needsWork || (isOwner && d.cloudflare)) && (
          <button
            type="button"
            onClick={() => setOpen((o) => !o)}
            aria-expanded={open}
            className="inline-flex h-7 items-center gap-1 rounded-[8px] px-2.5 text-[12.5px] font-medium text-fg-muted hover:bg-surface-3 hover:text-fg"
          >
            {needsWork ? 'Set Up' : 'Cloudflare'}
            <ChevronRight className={cn('size-3.5 transition-transform duration-200', open && 'rotate-90')} />
          </button>
        )}
        <span className="flex items-center opacity-60 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
          <CopyButton value={d.hostname} label={`Copy ${d.hostname}`} />
          <IconButton size="sm" label={`Remove ${d.hostname}`} onClick={onRemove}>
            <Trash2 className="size-3.5" />
          </IconButton>
        </span>
      </div>

      {open && !needsWork && showCloudflare && (
        <div className="mx-3 mb-3 animate-expand">
          <CloudflareDomain d={d} live={d.dns?.state === 'live'} onDomain={replace} />
        </div>
      )}

      {needsWork && open && (
        <div className="mx-3 mb-3 flex flex-col gap-3.5 rounded-[12px] bg-surface p-4 shadow-[inset_0_0_0_1px_var(--border)] animate-expand">
          <p className="text-[13px] leading-relaxed">{d.dns.detail}</p>
          {showCloudflare && <CloudflareDomain d={d} live={false} onDomain={replace} />}
          {isOwner && !showCloudflare && cloudflare.data && !cloudflare.data.connected && (
            <ConnectCloudflareHint onCloudflare={d.dns?.dnsHost === 'Cloudflare'} />
          )}
          {d.dns.found.length > 0 && (
            <p className="text-[12px] text-fg-muted">
              Now: <span className="font-mono text-fg">{d.dns.found.join(' · ')}</span>
            </p>
          )}
          {d.cloudflare && d.dns.state !== 'ready' && (
            <p className="text-[12px] text-fg-muted">
              The record is in Cloudflare; public DNS shows it within a few minutes, and Servera checks again on its own.
            </p>
          )}
          {!d.cloudflare && d.records && d.records.length > 0 && (
            <div>
              <p className="mb-2 text-[12.5px] font-medium">
                {d.dns.state === 'ready'
                  ? 'The record is in place:'
                  : showCloudflare && !d.cloudflare
                    ? 'Or set it yourself:'
                    : 'At your DNS provider, set:'}
              </p>
              <table className="w-full overflow-hidden rounded-[10px] text-[12.5px] shadow-[inset_0_0_0_1px_var(--border)]">
                <thead className="bg-surface-2/60 text-left text-[11.5px] text-fg-subtle">
                  <tr className="[&>th]:px-3 [&>th]:py-1.5 [&>th]:font-medium">
                    <th className="w-20">Type</th>
                    <th className="w-40">Name</th>
                    <th>Value</th>
                  </tr>
                </thead>
                <tbody className="font-mono">
                  {d.records.map((r) => (
                    <tr key={r.type + r.name + r.value} className="border-t border-border [&>td]:px-3 [&>td]:py-1.5">
                      <td>{r.type}</td>
                      <td>{r.name}</td>
                      <td>
                        <span className="flex items-center justify-between gap-2">
                          <span className="truncate">{r.value}</span>
                          {!r.value.includes(' ') && <CopyInline value={r.value} label={`Copy ${r.value}`} />}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {d.dns.state === 'proxied' || d.dns.provider === 'Cloudflare' ? (
                <p className="mt-2 text-[12px] text-fg-muted">
                  In Cloudflare, set the record to <span className="font-medium text-fg">DNS only</span> (grey cloud) until the
                  domain is live; the proxy can be turned back on afterwards.
                </p>
              ) : (
                <p className="mt-2 text-[12px] text-fg-muted">Lower the record&apos;s TTL first if you may want to move back quickly.</p>
              )}
            </div>
          )}
          <div className="flex items-center justify-between gap-3 border-t border-border pt-3">
            <span className="text-[12px] text-fg-subtle">
              {recheck.error ? (
                <span className="text-danger">{errorMessage(recheck.error)}</span>
              ) : d.dns.checkedAt ? (
                `Checked ${relativeTime(d.dns.checkedAt)} · again every 10 minutes`
              ) : (
                'Not checked yet'
              )}
            </span>
            <button
              type="button"
              onClick={() => recheck.mutate()}
              disabled={recheck.isPending || checked}
              className="inline-flex h-8 items-center gap-1.5 rounded-[9px] px-3 text-[12.5px] font-medium shadow-[inset_0_0_0_1px_var(--border-strong)] hover:bg-surface-2 disabled:opacity-70"
            >
              {checked ? <DrawnCheck /> : <RefreshCw className={cn('size-3.5', recheck.isPending && 'animate-spin')} />}
              {checked ? 'Checked' : recheck.isPending ? 'Checking…' : 'Check Again'}
            </button>
          </div>
        </div>
      )}
    </li>
  )
}
