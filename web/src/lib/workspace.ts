import { queryOptions, useQuery } from '@tanstack/react-query'
import { useSyncExternalStore } from 'react'
import { api } from './api'
import { meQuery } from './queries'
import { useProject } from './queries'
import type { UUID, Workspace } from './types'

/**
 * The workspace the dashboard follows (ADR 0042), remembered per browser. Someone with one
 * workspace never meets this: it is the first, and stays so.
 */
const KEY = 'servera.workspace'
const listeners = new Set<() => void>()

function read(): string | null {
  try {
    return localStorage.getItem(KEY)
  } catch {
    return null
  }
}

export function setCurrentWorkspace(id: UUID) {
  if (read() === id) return
  try {
    localStorage.setItem(KEY, id)
  } catch {
    // private mode: the choice lasts for this page only
  }
  listeners.forEach((l) => l())
}

function subscribe(l: () => void) {
  listeners.add(l)
  window.addEventListener('storage', l)
  return () => {
    listeners.delete(l)
    window.removeEventListener('storage', l)
  }
}

/** The current workspace (the chosen one, else the first) and all of the user's. */
export function useWorkspace(): { current?: Workspace; workspaces: Workspace[] } {
  const me = useQuery(meQuery)
  const id = useSyncExternalStore(subscribe, read, () => null)
  const workspaces = me.data?.workspaces ?? []
  return { current: workspaces.find((w) => w.id === id) ?? workspaces[0], workspaces }
}

/**
 * Whether the user administers the project: its workspace's owners and admins, the role the
 * server checks for a project admin's actions. False until the project has loaded.
 */
export function useIsProjectAdmin(projectId: UUID): boolean {
  const project = useProject(projectId)
  const { workspaces } = useWorkspace()
  const role = workspaces.find((w) => w.id === project.data?.project.workspaceId)?.role
  return role === 'owner' || role === 'admin'
}

/** The repositories of the GitHub accounts the current workspace may use (ADR 0042). */
export function githubReposQuery(workspace: UUID | undefined) {
  return queryOptions({
    queryKey: ['github', 'repos', workspace ?? ''],
    queryFn: () => api.githubRepos(workspace as UUID),
    enabled: !!workspace,
    staleTime: 60_000,
    retry: false,
    meta: { silent: true },
  })
}

export function useGitHubRepos() {
  const { current } = useWorkspace()
  return useQuery(githubReposQuery(current?.id))
}
