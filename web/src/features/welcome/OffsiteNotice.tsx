import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { CloudOff } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { api } from '@/lib/api'
import { keys, useIsAdmin } from '@/lib/queries'

/**
 * On Projects, for owners: databases run and nothing is copied off this server, so losing it loses
 * their data. It says so once, plainly, and goes away when off-site backups are set up or the owner
 * says they keep backups another way. It never blocks anything. While the setup list shows (it has
 * an off-site step), this stays out of the way.
 */
export function OffsiteNotice() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const isOwner = useIsAdmin()
  const list = useQuery({ queryKey: keys.checklist, queryFn: api.checklist, enabled: isOwner })
  const dismiss = useMutation({
    mutationFn: () => api.setOffsiteNoticeDismissed(true),
    onSuccess: (c) => qc.setQueryData(keys.checklist, c),
  })
  const c = list.data
  if (!isOwner || !c?.offsiteNotice) return null
  const setupShows = !c.dismissed && c.items.some((i) => !i.done)
  if (setupShows) return null

  return (
    <section
      aria-label="Off-site backups"
      className="mb-8 flex items-start gap-4 rounded-[18px] bg-surface-2/50 p-5 shadow-[inset_0_0_0_1px_var(--border)] animate-rise"
    >
      <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-warning-soft text-warning" aria-hidden>
        <CloudOff className="size-4.5" />
      </span>
      <div className="min-w-0 flex-1">
        <h2 className="text-[15px] font-semibold">Your databases are backed up only on this server</h2>
        <p className="mt-0.5 max-w-[68ch] text-[13px] text-fg-muted">
          If the server is lost, the backups go with it. An off-site target (S3-compatible storage or SFTP) keeps encrypted
          copies elsewhere, and for Postgres every minute of changes.
        </p>
        <div className="mt-3 flex flex-wrap gap-2">
          <Button size="sm" variant="secondary" onClick={() => void navigate({ to: '/welcome', search: { step: 'backups' } })}>
            Set up off-site backups
          </Button>
          <Button size="sm" variant="ghost" loading={dismiss.isPending} onClick={() => dismiss.mutate()}>
            I keep backups another way
          </Button>
        </div>
      </div>
    </section>
  )
}
