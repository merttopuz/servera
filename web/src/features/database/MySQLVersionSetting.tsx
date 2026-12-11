import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowUpCircle } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/Button'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { ErrorState } from '@/components/ui/EmptyState'
import { SkeletonRows } from '@/components/ui/Skeleton'
import { api, errorMessage } from '@/lib/api'
import { useIsAdmin } from '@/lib/queries'
import { Setting } from '../service/settings/primitives'
import { SupportRow } from './SupportRow'
import type { ServicePanelContext } from '../service/ServicePanel'

const NAME = { mysql: 'MySQL', mariadb: 'MariaDB' } as const

/**
 * What a MySQL or MariaDB database runs (ADR 0027), and the upgrade in place to a newer LTS release:
 * one way, applied with a deploy that backs the database up first and refuses an image that cannot
 * open the data.
 */
export function MySQLVersionSetting({ ctx }: { ctx: ServicePanelContext }) {
  const { service, deployment } = ctx.node
  const envId = ctx.environment.id
  const qc = useQueryClient()
  const isOwner = useIsAdmin()
  const running = deployment?.status === 'active'
  const key = ['service', service.id, envId, 'db', 'version']
  const info = useQuery({ queryKey: key, queryFn: () => api.mysqlVersion(service.id, envId), enabled: running })
  const [target, setTarget] = useState<string>()
  const upgrade = useMutation({
    mutationFn: (version: string) => api.mysqlUpgrade(service.id, envId, version),
    meta: { silent: true },
    onSuccess: () => {
      setTarget(undefined)
      ctx.markPending()
      toast.info('Deploy the database to upgrade it')
      void qc.invalidateQueries({ queryKey: key })
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const d = info.data
  const name = d ? NAME[d.flavor] : service.template === 'mariadb' ? 'MariaDB' : 'MySQL'

  return (
    <Setting
      title="Version"
      description={`The ${name} release this database runs. A newer LTS release is an upgrade in place.`}
      keywords="version upgrade mysql mariadb lts image release"
    >
      {!running ? (
        <p className="text-[13px] text-fg-muted">Start the database to see its version.</p>
      ) : info.isError ? (
        <ErrorState message={errorMessage(info.error)} onRetry={() => void info.refetch()} />
      ) : !d ? (
        <SkeletonRows rows={2} />
      ) : (
        <div className="flex flex-col gap-3">
          <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 text-[13px]">
            <dt className="text-fg-muted">Version</dt>
            <dd className="font-medium">
              {name} {d.version}
            </dd>
            <SupportRow name={name} support={d.support} />
          </dl>
          {d.upgrades.length > 0 && (
            <div className="flex items-center gap-3 rounded-[12px] bg-surface-2/60 px-4 py-3">
              <p className="min-w-0 flex-1 text-[12.5px] leading-snug">
                <span className="font-medium">
                  {name} {d.upgrades[0]} LTS is available.
                </span>{' '}
                <span className="text-fg-muted">An upgrade in place, with a backup first.</span>
              </p>
              {isOwner && (
                <Button size="sm" variant="outline" onClick={() => setTarget(d.upgrades[0])}>
                  Upgrade…
                </Button>
              )}
            </div>
          )}
        </div>
      )}
      <ConfirmDialog
        open={!!target}
        onOpenChange={(o) => !o && setTarget(undefined)}
        icon={<ArrowUpCircle className="size-5" />}
        title={`Upgrade to ${name} ${target}?`}
        description={
          <>
            The upgrade applies with the next deploy: the database is backed up, restarts on {name} {target} and converts its data
            when it opens it, which takes a moment for a large one. There is no way back to {d?.version}: to undo it, restore the
            backup into a new database. Check the release notes for changes your application may notice.
          </>
        }
        confirmLabel="Upgrade"
        loading={upgrade.isPending}
        onConfirm={() => target && upgrade.mutate(target)}
      />
    </Setting>
  )
}
