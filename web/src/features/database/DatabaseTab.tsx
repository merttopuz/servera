import { Database } from 'lucide-react'
import { useState } from 'react'
import { EmptyState } from '@/components/ui/EmptyState'
import { TabsContent, TabsList, TabsRoot, TabsTrigger } from '@/components/ui/Tabs'
import { useIsAdmin } from '@/lib/queries'
import type { ServicePanelContext } from '../service/ServicePanel'
import { HealthView } from './HealthView'
import { MongoData } from './MongoData'
import { PgData } from './PgData'
import { QueryView } from './QueryView'
import { RedisData } from './RedisData'

type View = 'data' | 'query' | 'health'

export type BrowserEngine = 'postgres' | 'mysql' | 'mongo' | 'redis'

/** The browser's engine for a template: MariaDB is browsed as MySQL, Valkey as Redis. */
function engineOf(template: string): BrowserEngine | null {
  if (template === 'postgres') return 'postgres'
  if (template === 'mysql' || template === 'mariadb') return 'mysql'
  if (template === 'mongo') return 'mongo'
  if (template === 'valkey' || template === 'redis') return 'redis'
  return null
}

/**
 * The Database tab (experience.md, "Database"): Data to browse and edit, Query to ask, Health
 * for what the numbers mean. Everything runs inside the database's own container.
 */
export function DatabaseTab({ ctx }: { ctx: ServicePanelContext }) {
  const { service, deployment } = ctx.node
  const envId = ctx.environment.id
  const canEdit = useIsAdmin()
  const storeKey = `servera.db-view.${service.id}`
  const [view, setView] = useState<View>(() => (sessionStorage.getItem(storeKey) as View) || 'data')
  const engine = engineOf(service.template)

  if (!engine) {
    return (
      <div className="px-7 pt-8">
        <EmptyState icon={<Database />} title="This database cannot be browsed here" description="Use the console instead: servera connect." />
      </div>
    )
  }
  if (deployment?.status !== 'active') {
    return (
      <div className="px-7 pt-8">
        <EmptyState icon={<Database />} title="The database is not running" description="Deploy it, and its data shows here." />
      </div>
    )
  }
  return (
    <TabsRoot
      value={view}
      onValueChange={(v) => {
        setView(v as View)
        sessionStorage.setItem(storeKey, v)
      }}
      className="flex h-full min-h-0 flex-col px-7 pt-4"
    >
      <TabsList label="Database views">
        <TabsTrigger value="data">Data</TabsTrigger>
        <TabsTrigger value="query">Query</TabsTrigger>
        <TabsTrigger value="health">Health</TabsTrigger>
      </TabsList>
      <TabsContent value="data" className="flex min-h-0 flex-1 flex-col pb-5 focus:outline-none">
        {engine === 'postgres' || engine === 'mysql' ? (
          <PgData serviceId={service.id} envId={envId} canEdit={canEdit} />
        ) : engine === 'mongo' ? (
          <MongoData serviceId={service.id} envId={envId} canEdit={canEdit} />
        ) : (
          <RedisData serviceId={service.id} envId={envId} canEdit={canEdit} />
        )}
      </TabsContent>
      <TabsContent value="query" className="flex min-h-0 flex-1 flex-col pb-5 focus:outline-none">
        <QueryView serviceId={service.id} envId={envId} engine={engine} canEdit={canEdit} />
      </TabsContent>
      <TabsContent value="health" className="min-h-0 flex-1 overflow-y-auto focus:outline-none">
        <HealthView serviceId={service.id} envId={envId} engine={engine} canEdit={canEdit} onPendingDeploy={ctx.markPending} />
      </TabsContent>
    </TabsRoot>
  )
}
