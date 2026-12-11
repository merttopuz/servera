import type { GitHubRepo } from './types'

/** owner/name, the way a GitHub repository is written. */
export const GITHUB_REPO_RE = /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})\/[A-Za-z0-9._-]{1,100}$/

/** A repository's https:// (or, on a private network, http://) address with at least owner/name. */
const REPO_URL_RE = /^https?:\/\/[^/\s?#]+\/[^\s?#]+\/[^\s?#]+$/

/**
 * A repository as the API takes it: owner/name for GitHub (from what may be its URL), any other
 * Git server's repository by its address (ADR 0044).
 */
export function repoName(repo: string | undefined): string {
  const r = (repo ?? '').trim().replace(/\/+$/, '')
  if (/^https:\/\/(www\.)?github\.com\//i.test(r)) return r.replace(/^https:\/\/(www\.)?github\.com\//i, '').replace(/\.git$/, '')
  return r
}

/** Whether the text names a repository: GitHub's owner/name or another server's address. */
export function isRepoRef(repo: string | undefined): boolean {
  const r = repoName(repo)
  return GITHUB_REPO_RE.test(r) || REPO_URL_RE.test(r)
}

/** How a repository reads in the dashboard: owner/name on GitHub, host/path elsewhere. */
export function repoLabel(repo: string | undefined): string {
  const r = repoName(repo)
  return r.replace(/^https?:\/\//, '').replace(/\.git$/, '')
}

/**
 * The provider a repository address points at, when the address says it: GitHub, gitlab.com and
 * Codeberg by name, a self-hosted server when its host name carries the product's name
 * (gitlab.example.com, gitea.lan). Otherwise plain Git.
 */
export function repoProvider(repo: string | undefined): GitProvider {
  const r = repoName(repo)
  if (GITHUB_REPO_RE.test(r)) return 'github'
  const host = /^https?:\/\/([^/:?#]+)/i.exec(r)?.[1]?.toLowerCase() ?? ''
  if (host === 'codeberg.org') return 'forgejo'
  for (const p of ['gitlab', 'forgejo', 'gitea'] as const) {
    if (host.split(/[.-]/).includes(p)) return p
  }
  return 'git'
}

/** What a picked repository becomes in a service's source: GitHub's owner/name, or the address. */
export function repoSource(r: GitHubRepo): string {
  return r.provider && r.provider !== 'github' && r.cloneUrl ? r.cloneUrl : r.fullName
}

/** A Git provider's name, as the API and the pickers say it (ADR 0044). */
export type GitProvider = 'github' | 'gitlab' | 'gitea' | 'forgejo' | 'git'

export const GIT_PROVIDER_NAMES: Record<GitProvider, string> = {
  github: 'GitHub',
  gitlab: 'GitLab',
  gitea: 'Gitea',
  forgejo: 'Forgejo',
  git: 'Git',
}
