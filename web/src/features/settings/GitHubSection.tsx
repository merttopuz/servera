import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ExternalLink, Plus, Settings2, Webhook } from 'lucide-react'
import { GitHubAvatar } from '@/components/GitHubAvatar'
import { GitHubMark as Github } from '@/components/ServiceIcon'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { ErrorState } from '@/components/ui/EmptyState'
import { Input } from '@/components/ui/Input'
import { Tooltip } from '@/components/ui/Tooltip'
import { SkeletonRows } from '@/components/ui/Skeleton'
import { api, errorMessage } from '@/lib/api'
import { gitConnectionsKey, githubAccounts } from '@/lib/githubAccounts'
import { GitServersSection } from './GitServersSection'
import type { GitHubStatus } from '@/lib/types'
import { GitHubAccountMark } from '@/components/GitHubAccounts'
import { CheckboxMark } from '@/components/ui/Checkbox'

const queryKey = ['settings', 'github'] as const

/** Submits the app manifest to GitHub with a real form POST (GitHub's manifest flow). */
function postManifest(url: string, manifest: Record<string, unknown>) {
  const form = document.createElement('form')
  form.method = 'POST'
  form.action = url
  const input = document.createElement('input')
  input.type = 'hidden'
  input.name = 'manifest'
  input.value = JSON.stringify(manifest)
  form.appendChild(input)
  document.body.appendChild(form)
  form.submit()
}

export function GitHubSection() {
  const qc = useQueryClient()
  const status = useQuery({ queryKey, queryFn: api.github })
  const [org, setOrg] = useState('')
  const [confirmDisconnect, setConfirmDisconnect] = useState(false)

  // Feedback after returning from GitHub (?github=installed|error|invalid-state).
  useEffect(() => {
    const params = new URLSearchParams(window.location.search)
    const result = params.get('github')
    if (!result) return
    if (result === 'installed') toast.success('GitHub App installed')
    else if (result === 'error') toast.error('GitHub did not complete the app creation. Try again.')
    else if (result === 'invalid-state') toast.error('The GitHub link expired. Start again from this page.')
    params.delete('github')
    const q = params.toString()
    window.history.replaceState(null, '', window.location.pathname + (q ? `?${q}` : '') + window.location.hash)
  }, [])

  const create = useMutation({
    // GitHub sends the browser back to where this started: a welcome step or Settings.
    mutationFn: () =>
      api.githubManifest(org.trim() || undefined, window.location.pathname.startsWith('/welcome') ? 'welcome' : 'settings'),
    meta: { silent: true },
    onSuccess: (m) => postManifest(m.url, m.manifest),
    onError: (err) => toast.error(errorMessage(err)),
  })
  const disconnect = useMutation({
    mutationFn: api.githubDisconnect,
    onSuccess: () => {
      setConfirmDisconnect(false)
      toast.success('GitHub App disconnected from Servera')
      void qc.invalidateQueries({ queryKey })
    },
  })

  return (
    <section aria-labelledby="settings-github-title" className="flex flex-col gap-4">
      <div>
        <h2 id="settings-github-title" className="text-[16px] font-semibold tracking-tight">
          GitHub
        </h2>
        <p className="mt-1 text-[13px] text-fg-muted">
          A private GitHub App owned by you gives Servera read access to the repositories you choose, deploys on push
          and shows deployment results next to each commit.
        </p>
      </div>

      {status.isPending ? (
        <SkeletonRows rows={2} />
      ) : status.isError ? (
        <ErrorState message={errorMessage(status.error)} onRetry={() => void status.refetch()} />
      ) : !status.data.configured ? (
        <div className="flex flex-col gap-5 rounded-[18px] bg-surface-2/70 p-6 shadow-[inset_0_0_0_1px_var(--border)]">
          <div className="flex items-start gap-4">
            <Github className="size-9 shrink-0 text-fg" />
            <div className="min-w-0 flex-1">
              <h3 className="text-[15px] font-semibold text-fg">Create a GitHub App</h3>
              <p className="mt-1 text-[13.5px] leading-relaxed text-fg/80">
                You confirm the app on GitHub, then choose which repositories it can read. Its credentials come back to
                Servera automatically and are stored encrypted.
              </p>
              {!status.data.webhooks && (
                <p className="mt-3 flex items-start gap-2 text-[12.5px] leading-relaxed text-warning">
                  <Webhook className="mt-0.5 size-3.5 shrink-0" />
                  <span>
                    {status.data.publicUrl} is not reachable from the internet, so the app is created without webhooks. New
                    commits are still picked up within 30 seconds by polling; webhooks turn on when Servera runs on a public
                    HTTPS domain.
                  </span>
                </p>
              )}
            </div>
          </div>
          {/* The field and its button share one row; the hint sits under both, so nothing moves. */}
          <div className="grid grid-cols-[1fr_auto] gap-x-3 gap-y-2">
            <label htmlFor="gh-org" className="col-span-2 text-[13px] font-medium text-fg">
              Organization <span className="font-normal text-fg-muted">(optional)</span>
            </label>
            <Input id="gh-org" value={org} onChange={(e) => setOrg(e.target.value)} placeholder="my-company" />
            <Button variant="primary" icon={<Github className="size-4" />} loading={create.isPending} onClick={() => create.mutate()} className="h-9">
              Create GitHub App
            </Button>
            <p className="col-span-2 text-[12.5px] text-fg-muted">Leave empty to create the app on your personal account.</p>
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-4 rounded-[18px] bg-surface-2/50 p-5 shadow-[inset_0_0_0_1px_var(--border)]">
          <div className="flex items-start gap-4">
            <Github className="size-9 shrink-0 text-fg" />
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-2">
                <h3 className="truncate text-[15px] font-semibold">{status.data.app?.name}</h3>
                <Badge tone="success">Connected</Badge>
                <Badge tone={status.data.webhooks ? 'info' : 'neutral'}>{status.data.webhooks ? 'Webhooks' : 'Polling'}</Badge>
              </div>
              <p className="mt-1 flex items-center gap-1.5 text-[13px] text-fg-muted">
                Owned by
                {status.data.app?.owner && <GitHubAvatar login={status.data.app.owner} px={18} />}
                <span className="font-medium text-fg">{status.data.app?.owner}</span>
              </p>
            </div>
            <a href={status.data.app?.htmlUrl} target="_blank" rel="noreferrer" className="text-xs text-fg-muted hover:text-fg">
              <span className="inline-flex items-center gap-1">
                App settings <ExternalLink className="size-3" />
              </span>
            </a>
          </div>
          {status.data.error && <p className="text-xs text-danger">{status.data.error}</p>}
          <div className="flex flex-col gap-2">
            <h4 className="text-xs font-medium text-fg-muted">Installed on</h4>
            {(status.data.installations ?? []).length === 0 ? (
              <p className="rounded-lg border border-dashed border-border px-3 py-4 text-center text-[13px] text-fg-muted">
                Not installed on any account yet. Install it to give Servera access to repositories.
              </p>
            ) : (
              <ul className="divide-y divide-border overflow-hidden rounded-[18px] bg-surface-2/50 shadow-[inset_0_0_0_1px_var(--border)]">
                {status.data.installations?.map((i) => (
                  <li key={i.id} className="flex items-center gap-3.5 px-4 py-3">
                    <GitHubAvatar login={i.account} organization={i.accountType === 'Organization'} />
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-[14px] font-medium">{i.account}</p>
                      <p className="mt-0.5 text-[12.5px] text-fg-muted">
                        {i.accountType === 'Organization' ? 'Organization' : 'Personal account'} ·{' '}
                        {i.repositorySelection === 'all' ? 'all repositories' : 'selected repositories'}
                      </p>
                    </div>
                    <Tooltip content="Choose repositories on GitHub">
                      <a
                        href={i.htmlUrl}
                        target="_blank"
                        rel="noreferrer"
                        aria-label={`Configure ${i.account}'s installation on GitHub`}
                        className="inline-flex size-9 items-center justify-center rounded-[9px] text-fg-muted transition-colors hover:bg-surface-3 hover:text-fg"
                      >
                        <Settings2 className="size-[18px]" />
                      </a>
                    </Tooltip>
                    <Tooltip content={`${i.account} on GitHub`}>
                      <a
                        href={`https://github.com/${encodeURIComponent(i.account)}`}
                        target="_blank"
                        rel="noreferrer"
                        aria-label={`${i.account} on GitHub`}
                        className="inline-flex size-9 items-center justify-center rounded-[9px] text-fg-muted transition-colors hover:bg-surface-3 hover:text-fg"
                      >
                        <ExternalLink className="size-[18px]" />
                      </a>
                    </Tooltip>
                  </li>
                ))}
              </ul>
            )}
          </div>
          <div className="flex items-center justify-between gap-3">
            <a href={status.data.installUrl} className="inline-flex">
              <Button size="sm" icon={<Plus className="size-4" />}>
                Install on Another Account
              </Button>
            </a>
            <Button size="sm" variant="ghost" onClick={() => setConfirmDisconnect(true)}>
              Disconnect
            </Button>
          </div>
        </div>
      )}

      <GitServersSection />
      {status.data && <GitHubAccessCard status={status.data} />}

      <ConfirmDialog
        open={confirmDisconnect}
        onOpenChange={setConfirmDisconnect}
        title="Disconnect the GitHub App?"
        description="Servera forgets the app's credentials. Private repositories can no longer be built until you connect an app again. The app itself stays on GitHub; delete it there if you no longer need it."
        confirmLabel="Disconnect"
        danger
        loading={disconnect.isPending}
        onConfirm={() => disconnect.mutate()}
      />
    </section>
  )
}

/**
 * Which workspaces may use which GitHub accounts (ADR 0042): the App's installations and the static
 * token are the installation's, and a workspace's members reach only the private repositories of the
 * accounts it was given. A table, workspaces down and accounts across; a click saves.
 */
function GitHubAccessCard({ status }: { status: GitHubStatus }) {
  const qc = useQueryClient()
  const connections = useQuery({ queryKey: gitConnectionsKey, queryFn: api.gitConnections })
  const accounts = githubAccounts(status, connections.data)
  const save = useMutation({
    mutationFn: ({ id, list }: { id: string; list: string[] }) => api.setWorkspaceGitHub(id, list),
    onSuccess: () => qc.invalidateQueries({ queryKey }),
    onError: (e) => toast.error(errorMessage(e)),
  })
  if (accounts.length === 0 || !status.workspaces?.length) return null
  return (
    <section className="mt-10 flex flex-col gap-4">
      <div>
        <h3 className="text-[16px] font-semibold tracking-tight">Workspaces</h3>
        <p className="mt-1 text-[13px] text-fg-muted">
          Whose private repositories each workspace's members can list, build and deploy on every push. Public repositories work in every
          workspace.
        </p>
      </div>
      <div className="overflow-x-auto rounded-[18px] bg-surface-2/50 shadow-[inset_0_0_0_1px_var(--border)]">
        <table className="w-full border-collapse text-left">
          <thead>
            <tr className="border-b border-border">
              <th className="px-4 py-3 text-[12px] font-medium text-fg-subtle">Workspace</th>
              {accounts.map((a) => (
                <th key={a.id} className="px-4 py-3">
                  <span className="flex items-center gap-2 text-[13px] font-medium text-fg">
                    <GitHubAccountMark account={a} px={22} />
                    <span className="truncate">{a.label}</span>
                  </span>
                </th>
              ))}
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {status.workspaces.map((w) => {
              const all = w.accounts.includes('*')
              const has = (id: string) => all || w.accounts.includes(id)
              const toggle = (id: string) => {
                const current = all ? accounts.map((x) => x.id) : w.accounts
                save.mutate({ id: w.id, list: current.includes(id) ? current.filter((x) => x !== id) : [...current, id] })
              }
              return (
                <tr key={w.id}>
                  <td className="px-4 py-3 text-[14px] font-medium">{w.name}</td>
                  {accounts.map((a) => {
                    const on = has(a.id)
                    return (
                      <td key={a.id} className="px-4 py-2">
                        <button
                          type="button"
                          role="checkbox"
                          aria-checked={on}
                          aria-label={`${w.name} may use ${a.label}`}
                          disabled={save.isPending}
                          onClick={() => toggle(a.id)}
                          className="flex size-9 items-center justify-center rounded-[9px] transition-colors hover:bg-surface-3"
                        >
                          <CheckboxMark checked={on} />
                        </button>
                      </td>
                    )
                  })}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </section>
  )
}
