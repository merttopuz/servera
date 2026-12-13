import * as RP from '@radix-ui/react-popover'
import { useQuery } from '@tanstack/react-query'
import { Braces, Ellipsis, Globe2, Sparkles } from 'lucide-react'
import { forwardRef, useEffect, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { ServiceIcon } from '@/components/ServiceIcon'
import { Tooltip } from '@/components/ui/Tooltip'
import { api } from '@/lib/api'
import { cn } from '@/lib/cn'
import { keys } from '@/lib/queries'
import {
  insertReference,
  rankCandidates,
  referenceAtCaret,
  referenceCandidates,
  splitReferences,
  type Candidate,
  type Match,
  type References,
} from '@/lib/references'
import type { SourceConfig } from '@/lib/types'

/** Where a value is written: the project and environment, and the service it belongs to (none for shared). */
export interface ReferenceContext {
  projectId: string
  environmentId: string
  serviceId?: string
}

/** Every variable a value in the environment can reference, by name (GET /projects/{id}/references). */
export function useReferences(ctx?: ReferenceContext) {
  const q = useQuery({
    queryKey: keys.references(ctx?.projectId ?? '', ctx?.environmentId ?? ''),
    queryFn: () => api.references(ctx!.projectId, ctx!.environmentId),
    enabled: !!ctx,
    staleTime: 15_000,
  })
  const candidates = useMemo(() => (q.data ? referenceCandidates(q.data, ctx?.serviceId) : []), [q.data, ctx?.serviceId])
  const known = useMemo(() => new Set(candidates.map((c) => c.path.toLowerCase())), [candidates])
  return { refs: q.data, candidates, known }
}

const SHOWN = 15

export interface ReferenceInputHandle {
  focus: () => void
  /** Starts a reference at the caret ("${{") and opens the list, as typing "$" does. */
  startReference: () => void
}

/**
 * A value field that knows variable references (ADR 0026's sibling for variables): ${{…}}
 * references are highlighted where they are written (amber when they point at nothing), and
 * typing "$" opens every variable the value can use, matched as you type ("pgs" finds Postgres).
 * Arrow keys move, Enter or Tab inserts, Escape closes. One line, or several with multiline.
 */
export const ReferenceInput = forwardRef<
  ReferenceInputHandle,
  {
    value: string
    onChange: (v: string) => void
    context?: ReferenceContext
    multiline?: boolean
    rows?: number
    placeholder?: string
    autoFocus?: boolean
    ariaLabel: string
    className?: string
    /** Enter without Shift, when the list is closed (single-line fields submit with it). */
    onEnter?: () => void
    onEscape?: () => void
    /** A control at the field's right edge, inside it. */
    trailing?: ReactNode
  }
>(function ReferenceInput({ value, onChange, context, multiline, rows = 1, placeholder, autoFocus, ariaLabel, className, onEnter, onEscape, trailing }, ref) {
  const area = useRef<HTMLTextAreaElement>(null)
  const mirror = useRef<HTMLDivElement>(null)
  const { refs, candidates, known } = useReferences(context)
  const [caret, setCaret] = useState(0)
  const [dismissed, setDismissed] = useState<number | null>(null) // the "$" position Escape closed
  const [active, setActive] = useState(0)
  const [expanded, setExpanded] = useState(false)
  const pendingCaret = useRef<number | null>(null)

  const typing = context ? referenceAtCaret(value, caret) : null
  const matches = useMemo(() => (typing ? rankCandidates(typing.query, candidates) : []), [typing?.query, candidates]) // eslint-disable-line react-hooks/exhaustive-deps
  const open = !!typing && dismissed !== typing.start && matches.length > 0
  const shown = expanded ? matches : matches.slice(0, SHOWN)
  const activeIndex = Math.min(active, Math.max(0, shown.length - 1))

  useImperativeHandle(ref, () => ({
    focus: () => area.current?.focus(),
    startReference: () => {
      const el = area.current
      if (!el) return
      const at = el.selectionStart ?? value.length
      const next = value.slice(0, at) + '${{' + value.slice(el.selectionEnd ?? at)
      pendingCaret.current = at + 3
      setDismissed(null)
      onChange(next)
      el.focus()
    },
  }))

  // Puts the caret where an insertion left it, once React has written the new value.
  useLayoutEffect(() => {
    const el = area.current
    if (el && pendingCaret.current !== null) {
      el.setSelectionRange(pendingCaret.current, pendingCaret.current)
      setCaret(pendingCaret.current)
      pendingCaret.current = null
    }
  }, [value])
  // A single line grows with its text when it wraps; a multi-line field keeps its rows.
  useLayoutEffect(() => {
    const el = area.current
    if (!el || multiline) return
    el.style.height = 'auto'
    el.style.height = `${el.scrollHeight}px`
  }, [value, multiline])

  const pick = (c: Candidate) => {
    if (!typing) return
    const r = insertReference(value, typing.start, caret, c.path)
    pendingCaret.current = r.caret
    setExpanded(false)
    setActive(0)
    onChange(r.text)
  }

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (open) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        const n = shown.length
        setActive((a) => (Math.min(a, n - 1) + (e.key === 'ArrowDown' ? 1 : n - 1)) % n)
        return
      }
      if (e.key === 'Enter' || e.key === 'Tab') {
        e.preventDefault()
        const m = shown[activeIndex]
        if (m) pick(m.candidate)
        return
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        setDismissed(typing!.start)
        return
      }
    }
    if (e.key === 'Escape' && onEscape) {
      e.stopPropagation()
      onEscape()
      return
    }
    if (e.key === 'Enter' && !e.shiftKey && !multiline) {
      e.preventDefault()
      onEnter?.()
    }
  }

  const syncScroll = () => {
    if (mirror.current && area.current) {
      mirror.current.scrollTop = area.current.scrollTop
      mirror.current.scrollLeft = area.current.scrollLeft
    }
  }

  const parts = splitReferences(value, refs ? known : undefined)
  // Field and mirror share every metric so the highlight sits exactly under the text.
  const metrics = 'px-3 py-1.5 font-mono text-[13px] leading-[1.55] whitespace-pre-wrap break-all'

  return (
    <RP.Root open={open}>
      <RP.Anchor asChild>
        <div
          className={cn(
            'relative w-full rounded-[8px] bg-[var(--field)] shadow-[inset_0_0_0_1px_var(--border-strong)] transition-shadow',
            'focus-within:shadow-[inset_0_0_0_1px_var(--fg-subtle),0_0_0_4px_var(--accent-soft)]',
            className,
          )}
        >
          <div ref={mirror} aria-hidden className={cn('pointer-events-none absolute inset-0 overflow-hidden text-transparent', metrics, !!trailing && 'pr-10')}>
            {parts.map((p, i) =>
              p.ref ? (
                <span
                  key={i}
                  className={cn(
                    'rounded-[4px] [box-decoration-break:clone]',
                    p.known ? 'bg-[color-mix(in_srgb,var(--fg)_12%,transparent)]' : 'bg-warning-soft shadow-[inset_0_-1.5px_0_var(--warning)]',
                  )}
                >
                  {p.text}
                </span>
              ) : (
                <span key={i}>{p.text}</span>
              ),
            )}
            {'​'}
          </div>
          <textarea
            ref={area}
            aria-label={ariaLabel}
            aria-autocomplete={context ? 'list' : undefined}
            aria-expanded={context ? open : undefined}
            role={context ? 'combobox' : undefined}
            placeholder={placeholder}
            autoFocus={autoFocus}
            spellCheck={false}
            rows={multiline ? rows : 1}
            value={value}
            onChange={(e) => {
              setCaret(e.target.selectionStart)
              setActive(0)
              setExpanded(false)
              onChange(e.target.value)
            }}
            onSelect={(e) => setCaret(e.currentTarget.selectionStart)}
            onKeyDown={onKeyDown}
            onScroll={syncScroll}
            onBlur={() => setDismissed(typing?.start ?? null)}
            onFocus={() => setDismissed(null)}
            className={cn(
              'relative block w-full resize-none bg-transparent text-fg caret-[var(--fg)] outline-none placeholder:text-fg-subtle',
              metrics,
              multiline ? 'resize-y overflow-auto' : 'overflow-hidden',
              !!trailing && 'pr-10',
            )}
          />
          {trailing && <div className="absolute top-1 right-1">{trailing}</div>}
        </div>
      </RP.Anchor>
      <RP.Portal>
        <RP.Content
          align="start"
          sideOffset={6}
          onOpenAutoFocus={(e) => e.preventDefault()}
          onCloseAutoFocus={(e) => e.preventDefault()}
          onMouseDown={(e) => e.preventDefault()} // keep the caret in the field
          className="z-50 max-h-[min(420px,var(--radix-popover-content-available-height))] w-[var(--radix-popover-trigger-width)] min-w-[320px] overflow-y-auto rounded-[12px] bg-material p-1.5 shadow-pop backdrop-blur-xl animate-fade-in"
        >
          <ul role="listbox" aria-label="Variables to reference">
            {shown.map((m, i) => (
              <Row key={m.candidate.path} m={m} active={i === activeIndex} refs={refs} onHover={() => setActive(i)} onPick={() => pick(m.candidate)} />
            ))}
          </ul>
          {!expanded && matches.length > SHOWN && (
            <button
              type="button"
              onClick={() => setExpanded(true)}
              className="flex h-9 w-full items-center gap-2.5 rounded-[8px] px-2.5 text-[13px] text-fg-muted hover:bg-surface-2 hover:text-fg"
            >
              <Ellipsis className="size-4" />
              Show {matches.length - SHOWN} More
            </button>
          )}
        </RP.Content>
      </RP.Portal>
    </RP.Root>
  )
})

function Row({ m, active, refs, onHover, onPick }: { m: Match; active: boolean; refs?: References; onHover: () => void; onPick: () => void }) {
  const ref = useRef<HTMLLIElement>(null)
  useEffect(() => {
    if (active) ref.current?.scrollIntoView({ block: 'nearest' })
  }, [active])
  const c = m.candidate
  const svc = c.serviceId ? refs?.services.find((s) => s.id === c.serviceId) : undefined
  const hits = new Set(m.hits)
  return (
    <li
      ref={ref}
      role="option"
      aria-selected={active}
      onMouseMove={onHover}
      onClick={onPick}
      className={cn('flex h-9 cursor-default items-center gap-2.5 rounded-[8px] px-2.5', active && 'bg-surface-2')}
    >
      <span className="flex size-5 shrink-0 items-center justify-center text-fg-muted">
        {svc ? (
          <ServiceIcon service={{ kind: svc.kind as never, template: svc.template, icon: svc.icon }} source={{ type: svc.sourceType } as SourceConfig} size="sm" className="size-5 rounded-[5px] bg-transparent" />
        ) : c.kind === 'shared' ? (
          <Globe2 className="size-4" />
        ) : c.kind === 'provided' ? (
          <Tooltip content="Provided by Servera">
            <Sparkles className="size-3.5" />
          </Tooltip>
        ) : (
          <Braces className="size-4" />
        )}
      </span>
      <span className="min-w-0 truncate font-mono text-[12.5px] text-fg-muted">
        {'${{'}
        {[...c.path].map((ch, i) => (
          <span key={i} className={cn(hits.has(i) ? 'text-fg underline decoration-fg-subtle underline-offset-[3px]' : active && 'text-fg')}>
            {ch}
          </span>
        ))}
        {'}}'}
      </span>
    </li>
  )
}
