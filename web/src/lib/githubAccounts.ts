import { GIT_PROVIDER_NAMES } from './github'
import type { GitConnection, GitHubStatus } from './types'

export const gitConnectionsKey = ['settings', 'git', 'connections'] as const

/**
 * An account a workspace may use (ADR 0042, 0044): a GitHub App installation, the static GitHub
 * token, or a GitLab, Gitea or Forgejo connection.
 */
export interface GitHubAccount {
  id: string // lowercase GitHub login, "@token", or "gitlab:<id>" / "gitea:<id>"
  label: string
  detail: string
  org: boolean
  /** A connection's provider; undefined for GitHub's accounts. */
  provider?: 'gitlab' | 'gitea' | 'forgejo'
}

export function githubAccounts(status: GitHubStatus | undefined, connections: GitConnection[] = []): GitHubAccount[] {
  return [
    ...(status?.installations ?? []).map((i) => ({
      id: i.account.toLowerCase(),
      label: i.account,
      org: i.accountType === 'Organization',
      detail: `${i.accountType === 'Organization' ? 'Organization' : 'Personal account'} · ${i.repositorySelection === 'all' ? 'all repositories' : 'selected repositories'}`,
    })),
    ...(status?.staticToken ? [{ id: '@token', label: 'Access token', org: false, detail: 'SERVERA_GITHUB_TOKEN on the server' }] : []),
    ...connections.map((c) => ({
      id: `${c.kind}:${c.id}`,
      label: c.name,
      org: false,
      provider: c.flavor ?? c.kind,
      detail: `${GIT_PROVIDER_NAMES[c.flavor ?? c.kind]} · as ${c.account}`,
    })),
  ]
}
