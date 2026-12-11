import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Check, ChevronRight, X } from 'lucide-react'
import { IconButton } from '@/components/ui/IconButton'
import { api } from '@/lib/api'
import { cn } from '@/lib/cn'
import { keys, useIsAdmin } from '@/lib/queries'
import { SETUP_ITEMS } from './steps'

/**
 * "Finish setting up" on Projects, for owners: what is left of the first-run steps, read from
 * the real state. It disappears when everything is done or when dismissed.
 */
export function SetupChecklist() {
  const qc = useQueryClient()
  const isOwner = useIsAdmin()
  const list = useQuery({ queryKey: keys.checklist, queryFn: api.checklist, enabled: isOwner })
  const dismiss = useMutation({
    mutationFn: () => api.setChecklistDismissed(true),
    onSuccess: (c) => qc.setQueryData(keys.checklist, c),
  })
  const c = list.data
  if (!isOwner || !c || c.dismissed) return null
  const done = c.items.filter((i) => i.done).length
  if (done === c.items.length) return null

  return (
    <section
      aria-label="Finish setting up"
      className="mb-8 rounded-[18px] bg-surface-2/50 p-5 shadow-[inset_0_0_0_1px_var(--border)] animate-rise"
    >
      <div className="flex items-center gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">Finish setting up Servera</h2>
          <p className="mt-0.5 text-[13px] text-fg-muted">
            {done} of {c.items.length} done. Each takes a minute, and you can do them in any order.
          </p>
        </div>
        <div className="h-1.5 w-32 overflow-hidden rounded-full bg-surface-3" aria-hidden>
          <div className="h-full rounded-full bg-success transition-[width] duration-500" style={{ width: `${(done / c.items.length) * 100}%` }} />
        </div>
        <IconButton size="sm" label="Dismiss the setup list" onClick={() => dismiss.mutate()}>
          <X className="size-4" />
        </IconButton>
      </div>
      <ul className="mt-4 grid grid-cols-3 gap-2">
        {c.items.map(({ id, done: isDone }) => {
          const item = SETUP_ITEMS[id]
          return (
            <li key={id}>
              <Link
                to="/welcome"
                search={{ step: item.step }}
                className={cn(
                  'group flex h-full items-start gap-3 rounded-[12px] px-3 py-2.5 transition-colors',
                  isDone ? 'text-fg-subtle' : 'hover:bg-surface-2',
                )}
              >
                <span
                  className={cn(
                    'mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full',
                    isDone ? 'bg-success text-bg' : 'shadow-[inset_0_0_0_1.5px_var(--border-strong)]',
                  )}
                >
                  {isDone && <Check className="size-3" strokeWidth={3} />}
                </span>
                <span className="min-w-0 flex-1">
                  <span className={cn('block text-[13.5px] font-medium', isDone ? 'line-through decoration-fg-subtle/50' : 'text-fg')}>
                    {item.title}
                  </span>
                  {!isDone && <span className="mt-0.5 block text-[12px] leading-snug text-fg-muted">{item.why}</span>}
                </span>
                {!isDone && <ChevronRight className="mt-0.5 size-4 shrink-0 text-fg-subtle transition-transform group-hover:translate-x-0.5" />}
              </Link>
            </li>
          )
        })}
      </ul>
    </section>
  )
}
