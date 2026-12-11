import type { GitHubStatus } from './types'

/** A GitHub account a workspace may use (ADR 0042): an installation of the App, or the static token. */
export interface GitHubAccount {
  id: string // lowercase login, or "@token"
  label: string
  detail: string
  org: boolean
}

export function githubAccounts(status: GitHubStatus | undefined): GitHubAccount[] {
  return [
    ...(status?.installations ?? []).map((i) => ({
      id: i.account.toLowerCase(),
      label: i.account,
      org: i.accountType === 'Organization',
      detail: `${i.accountType === 'Organization' ? 'Organization' : 'Personal account'} · ${i.repositorySelection === 'all' ? 'all repositories' : 'selected repositories'}`,
    })),
    ...(status?.staticToken ? [{ id: '@token', label: 'Access token', org: false, detail: 'SERVERA_GITHUB_TOKEN on the server' }] : []),
  ]
}
