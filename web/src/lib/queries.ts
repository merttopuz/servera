// Query keys and TanStack Query hooks for every API resource.
import { queryOptions, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, isApiError } from './api'
import { withViewTransition } from './motion'
import type { APIToken, Backup, Canvas, Service, ServiceConfig, UUID, VariablesPatch } from './types'

// An `all…` or `project…` key is a prefix: invalidating it reaches every key that starts with it.
export const keys = {
  setup: ['setup'] as const,
  me: ['me'] as const,
  version: ['system', 'version'] as const,
  cloudflare: ['settings', 'cloudflare'] as const,
  checklist: ['setup', 'checklist'] as const,
  templates: ['templates'] as const,
  nodes: ['nodes'] as const,
  nodeMetrics: (id: UUID, since: string) => ['node', id, 'metrics', since] as const,
  tokens: ['tokens'] as const,
  projects: ['projects'] as const,
  project: (id: UUID) => ['project', id] as const,
  allCanvases: ['canvas'] as const,
  projectCanvases: (projectId: UUID) => ['canvas', projectId] as const,
  canvas: (projectId: UUID, envId: UUID) => ['canvas', projectId, envId] as const,
  migration: (projectId: UUID) => ['project', projectId, 'migration'] as const,
  sharedVariables: (projectId: UUID, envId: UUID) => ['shared-variables', projectId, envId] as const,
  allReferences: ['references'] as const,
  references: (projectId: UUID, envId: UUID) => ['references', projectId, envId] as const,
  allServices: ['service'] as const,
  service: (id: UUID) => ['service', id] as const,
  serviceScoped: (id: UUID, envId: UUID) => ['service', id, envId] as const,
  config: (id: UUID, envId: UUID) => ['service', id, envId, 'config'] as const,
  variables: (id: UUID, envId: UUID) => ['service', id, envId, 'variables'] as const,
  changes: (id: UUID, envId: UUID) => ['service', id, envId, 'changes'] as const,
  deployments: (id: UUID, envId: UUID) => ['service', id, envId, 'deployments'] as const,
  domains: (id: UUID, envId: UUID) => ['service', id, envId, 'domains'] as const,
  tcpProxies: (id: UUID, envId: UUID) => ['service', id, envId, 'tcp-proxies'] as const,
  volumes: (id: UUID, envId: UUID) => ['service', id, envId, 'volumes'] as const,
  backups: (id: UUID, envId: UUID) => ['service', id, envId, 'backups'] as const,
  recovery: (id: UUID, envId: UUID) => ['service', id, envId, 'recovery'] as const,
  backupTarget: ['settings', 'backup-target'] as const,
  deployment: (id: UUID) => ['deployment', id] as const,
}

export const setupQuery = queryOptions({ queryKey: keys.setup, queryFn: api.getSetup, staleTime: 60_000 })
/** The running version and the newest release; the server looks every 6 hours. */
export const versionQuery = queryOptions({ queryKey: keys.version, queryFn: api.version, staleTime: 60 * 60_000 })

export const meQuery = queryOptions({ queryKey: keys.me, queryFn: api.me, staleTime: 5 * 60_000, retry: false })

export const useTemplates = () => useQuery({ queryKey: keys.templates, queryFn: api.templates, staleTime: Infinity })
export const useNodes = (refetchInterval: number | false = 5000) =>
  useQuery({ queryKey: keys.nodes, queryFn: api.nodes, refetchInterval })

/** Whether the user administers the installation (ADR 0042); owning a workspace is not enough. */
export function useIsAdmin(): boolean {
  const me = useQuery(meQuery)
  return me.data?.user.admin ?? false
}
export const useProjects = () => useQuery({ queryKey: keys.projects, queryFn: api.projects })

/** The signed-in user's API tokens: those made in Settings or for a project, and the CLIs and agents signed in. */
export const useTokens = () => useQuery({ queryKey: keys.tokens, queryFn: api.tokens })

/** `silent`: the caller shows a failure itself, in its form. */
export function useCreateToken({ silent = false } = {}) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: api.createToken,
    meta: { silent },
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.tokens }),
  })
}

export function useRevokeToken() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: api.deleteToken,
    onSuccess: (_r, id) => {
      // The row leaves in place before the list is fetched again.
      withViewTransition(() => qc.setQueryData<APIToken[]>(keys.tokens, (list) => list?.filter((t) => t.id !== id)))
      void qc.invalidateQueries({ queryKey: keys.tokens })
    },
  })
}
export const useProject = (id: UUID) => useQuery({ queryKey: keys.project(id), queryFn: () => api.project(id) })

export const useCanvas = (projectId: UUID, envId: UUID | undefined) =>
  useQuery({
    queryKey: keys.canvas(projectId, envId ?? ''),
    queryFn: () => api.canvas(projectId, envId as UUID),
    enabled: !!envId,
    refetchInterval: 3000,
  })

/** The project's move from Railway, if it has one; polled while a copy or the cutover runs. */
export const useMigration = (projectId: UUID) =>
  useQuery({
    queryKey: keys.migration(projectId),
    queryFn: () => api.migration(projectId).catch((e: unknown) => (isApiError(e) && e.status === 404 ? null : Promise.reject(e))),
    refetchInterval: (q) => {
      const m = q.state.data
      const busy = m?.environments.some(
        (e) => e.copies.some((c) => c.state === 'running') || e.cutover?.state === 'running' || e.cutover?.state === 'moving-back',
      )
      return busy ? 2000 : 15000
    },
  })

export const useServiceConfig = (id: UUID, envId: UUID) =>
  useQuery({ queryKey: keys.config(id, envId), queryFn: () => api.config(id, envId) })

export const useVariables = (id: UUID, envId: UUID, enabled = true) =>
  useQuery({ queryKey: keys.variables(id, envId), queryFn: () => api.variables(id, envId), enabled })

export const useSharedVariables = (projectId: UUID, envId: UUID) =>
  useQuery({ queryKey: keys.sharedVariables(projectId, envId), queryFn: () => api.sharedVariables(projectId, envId) })

export const useDeployments = (id: UUID, envId: UUID) =>
  useQuery({ queryKey: keys.deployments(id, envId), queryFn: () => api.deployments(id, envId), refetchInterval: 3000 })

export const useDomains = (id: UUID, envId: UUID) =>
  useQuery({ queryKey: keys.domains(id, envId), queryFn: () => api.domains(id, envId) })
export const useTCPProxies = (id: UUID, envId: UUID) =>
  useQuery({ queryKey: keys.tcpProxies(id, envId), queryFn: () => api.tcpProxies(id, envId) })

export const useVolumes = (id: UUID, envId: UUID) =>
  useQuery({ queryKey: keys.volumes(id, envId), queryFn: () => api.volumes(id, envId) })

export interface BackupWatch {
  /** When the backup was requested (ms since epoch). */
  since: number
  kind: string
}

/** The backup requested at `watch.since`, once it is listed with a final status. */
export function finishedBackup(list: Backup[] | undefined, watch: BackupWatch | null): Backup | undefined {
  if (!watch || !list) return undefined
  return list.find(
    (b) =>
      b.kind === watch.kind &&
      new Date(b.createdAt).getTime() >= watch.since - 5000 &&
      (b.status === 'succeeded' || b.status === 'failed'),
  )
}

/**
 * Backups of a database. Polls while a backup runs, while an off-site upload is pending,
 * and while a just-requested backup (`watch`) has not finished yet.
 */
export const useBackups = (id: UUID, envId: UUID, watch: BackupWatch | null = null) =>
  useQuery({
    queryKey: keys.backups(id, envId),
    queryFn: () => api.backups(id, envId),
    refetchInterval: (q) => {
      const list = q.state.data ?? []
      if (watch && !finishedBackup(list, watch)) return 2000
      if (list.some((b) => b.status === 'running' || b.status === 'pending')) return 2000
      if (list.some((b) => b.offsiteStatus === 'pending')) return 5000
      return false
    },
  })

export const useRecovery = (id: UUID, envId: UUID, enabled = true) =>
  useQuery({
    queryKey: keys.recovery(id, envId),
    queryFn: () => api.recovery(id, envId),
    enabled,
    refetchInterval: 15_000,
  })

export const useBackupTarget = () =>
  useQuery({ queryKey: keys.backupTarget, queryFn: api.backupTarget, retry: false })

// ---- mutations ----

/** Invalidates everything scoped to one service in one environment, plus the canvas. */
function useInvalidateService() {
  const qc = useQueryClient()
  return (serviceId: UUID, envId: UUID, projectId?: UUID) => {
    void qc.invalidateQueries({ queryKey: keys.serviceScoped(serviceId, envId) })
    if (projectId) void qc.invalidateQueries({ queryKey: keys.canvas(projectId, envId) })
    else void qc.invalidateQueries({ queryKey: keys.allCanvases })
  }
}

export function useDeploy(projectId: UUID, envId: UUID) {
  const invalidate = useInvalidateService()
  return useMutation({
    mutationFn: (serviceId: UUID) => api.deploy(serviceId, envId),
    onSuccess: (_d, serviceId) => invalidate(serviceId, envId, projectId),
  })
}

export function useRedeploy(projectId: UUID, envId: UUID) {
  const invalidate = useInvalidateService()
  return useMutation({
    mutationFn: ({ id, rollback }: { id: UUID; rollback?: boolean; serviceId: UUID }) => api.redeploy(id, rollback),
    onSuccess: (_d, v) => invalidate(v.serviceId, envId, projectId),
  })
}

export function useCancelDeployment(projectId: UUID, envId: UUID) {
  const invalidate = useInvalidateService()
  return useMutation({
    mutationFn: ({ id }: { id: UUID; serviceId: UUID }) => api.cancelDeployment(id),
    onSuccess: (_d, v) => invalidate(v.serviceId, envId, projectId),
  })
}

export function usePatchVariables(serviceId: UUID, envId: UUID) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (patch: VariablesPatch) => api.patchVariables(serviceId, envId, patch),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.variables(serviceId, envId) })
      void qc.invalidateQueries({ queryKey: keys.allReferences })
      void qc.invalidateQueries({ queryKey: keys.changes(serviceId, envId) })
      // The card shows when variables differ from the deployment's.
      void qc.invalidateQueries({ queryKey: keys.allCanvases })
    },
  })
}

/** What a service changed since its deployment; fetched only while there is something. */
export function useServiceChanges(serviceId: UUID, envId: UUID, enabled: boolean) {
  return useQuery({
    queryKey: keys.changes(serviceId, envId),
    queryFn: () => api.serviceChanges(serviceId, envId),
    enabled,
  })
}

export function useDiscardChanges(projectId: UUID, envId: UUID) {
  const invalidate = useInvalidateService()
  return useMutation({
    mutationFn: (serviceId: UUID) => api.discardChanges(serviceId, envId),
    onSuccess: (_d, serviceId) => invalidate(serviceId, envId, projectId),
  })
}

export function usePatchSharedVariables(projectId: UUID, envId: UUID) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (patch: VariablesPatch) => api.patchSharedVariables(projectId, envId, patch),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.sharedVariables(projectId, envId) })
      void qc.invalidateQueries({ queryKey: keys.references(projectId, envId) })
      // Resolved values of every service may change, and so may what waits for a deploy.
      void qc.invalidateQueries({ queryKey: keys.allServices })
      void qc.invalidateQueries({ queryKey: keys.canvas(projectId, envId) })
    },
  })
}

export function usePutConfig(projectId: UUID, serviceId: UUID, envId: UUID) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (cfg: ServiceConfig) => api.putConfig(serviceId, envId, cfg),
    onSuccess: (cfg) => {
      qc.setQueryData(keys.config(serviceId, envId), cfg)
      void qc.invalidateQueries({ queryKey: keys.canvas(projectId, envId) })
      void qc.invalidateQueries({ queryKey: keys.changes(serviceId, envId) })
    },
  })
}

export function useUpdateService(projectId: UUID) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, ...input }: { id: UUID; name?: string; canvasX?: number; canvasY?: number }) =>
      api.updateService(id, input),
    onSuccess: (svc: Service) => {
      // Patch every cached canvas of this project so the new name/position shows at once.
      qc.setQueriesData<Canvas>({ queryKey: keys.projectCanvases(projectId) }, (old) =>
        old
          ? { ...old, services: old.services.map((n) => (n.service.id === svc.id ? { ...n, service: svc } : n)) }
          : old,
      )
    },
  })
}
