import { useQuery } from '@tanstack/react-query'
import { Command } from 'cmdk'
import { Check, ChevronDown, GitBranch, Lock } from 'lucide-react'
import { useState } from 'react'
import { GitHubMark } from '@/components/ServiceIcon'
import { Input } from '@/components/ui/Input'
import { PopoverContent, PopoverRoot, PopoverTrigger } from '@/components/ui/Popover'
import { api, errorMessage } from '@/lib/api'
import { useGitHubRepos, useWorkspace } from '@/lib/workspace'
import { cn } from '@/lib/cn'
import { relativeTime } from '@/lib/format'
import { GITHUB_REPO_RE as REPO_RE, repoName } from '@/lib/github'

const itemClass =
  'flex h-10 cursor-default items-center gap-2.5 rounded-[8px] px-2.5 text-[14px] outline-none select-none data-[selected=true]:bg-surface-3'


/**
 * The repositories the GitHub App can read, newest push first, searched as you type. A public
 * repository it cannot list is taken as typed (owner/name).
 */
export function RepoPicker({ value, onChange }: { value: string; onChange: (repo: string, defaultBranch?: string) => void }) {
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState('')
  const repos = useGitHubRepos()
  const list = [...(repos.data ?? [])].sort((a, b) => b.pushedAt.localeCompare(a.pushedAt))
  const typed = repoName(q)
  const custom = REPO_RE.test(typed) && !list.some((r) => r.fullName.toLowerCase() === typed.toLowerCase())
  const pick = (repo: string, branch?: string) => {
    onChange(repo, branch)
    setOpen(false)
    setQ('')
  }
  return (
    <PopoverRoot open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        aria-label="Repository"
        className="flex h-11 w-full items-center gap-3 rounded-[12px] bg-[var(--field)] px-3.5 text-left shadow-[inset_0_0_0_1px_var(--border-strong)] outline-none hover:shadow-[inset_0_0_0_1px_var(--fg-subtle)] focus-visible:shadow-[inset_0_0_0_1px_var(--fg-subtle),0_0_0_4px_var(--accent-soft)] data-[state=open]:shadow-[inset_0_0_0_1px_var(--fg-subtle)]"
      >
        <GitHubMark className="size-5 shrink-0" />
        <span className={cn('min-w-0 flex-1 truncate text-[14px]', !value && 'text-fg-subtle')}>{value || 'Choose a repository'}</span>
        <ChevronDown className="size-4 shrink-0 text-fg-subtle" />
      </PopoverTrigger>
      <PopoverContent className="w-[var(--radix-popover-trigger-width)] min-w-80">
        <Command loop>
          <Command.Input
            autoFocus
            value={q}
            onValueChange={setQ}
            placeholder="Search, or type owner/name"
            className="h-12 w-full border-b border-border bg-transparent px-4 text-[14px] outline-none placeholder:text-fg-subtle"
          />
          <Command.List className="max-h-80 overflow-y-auto p-1.5">
            {repos.isError && (
              <p className="px-2.5 pt-2 pb-1.5 text-[12.5px] leading-relaxed text-fg-muted">
                Connect GitHub (Settings → GitHub) to list your repositories. A public one can be typed as owner/name.
              </p>
            )}
            {custom && (
              <Command.Item value={`custom:${typed}`} onSelect={() => pick(typed)} className={itemClass}>
                <GitHubMark className="size-4 shrink-0 text-fg-muted" />
                <span className="min-w-0 flex-1 truncate">
                  Use <span className="font-medium">{typed}</span>
                </span>
              </Command.Item>
            )}
            {list.map((r) => (
              <Command.Item key={r.fullName} value={r.fullName} onSelect={() => pick(r.fullName, r.defaultBranch)} className={itemClass}>
                <span className="flex w-4 shrink-0 justify-center">{r.fullName === value && <Check className="size-4" />}</span>
                <span className="min-w-0 flex-1 truncate">{r.fullName}</span>
                {r.private && <Lock className="size-3.5 shrink-0 text-fg-subtle" aria-label="Private" />}
                <span className="shrink-0 text-[12px] text-fg-subtle">{relativeTime(r.pushedAt)}</span>
              </Command.Item>
            ))}
            {repos.isPending && <p className="px-3 py-6 text-center text-[13px] text-fg-muted">Loading repositories…</p>}
            {!repos.isPending && <Command.Empty className="px-3 py-6 text-center text-[13px] text-fg-muted">No repository matches. Type owner/name.</Command.Empty>}
          </Command.List>
        </Command>
      </PopoverContent>
    </PopoverRoot>
  )
}

/**
 * The repository's branches, read from GitHub, default one marked. When GitHub cannot be read
 * (no access, no network), the branch is typed instead.
 */
export function BranchPicker({ repo, value, onChange }: { repo: string; value: string; onChange: (branch: string) => void }) {
  const [open, setOpen] = useState(false)
  const name = repoName(repo)
  const { current } = useWorkspace()
  const branches = useQuery({
    queryKey: ['github', 'branches', name, current?.id ?? ''],
    queryFn: () => api.githubBranches(name, current?.id as string),
    enabled: REPO_RE.test(name) && !!current,
    staleTime: 60_000,
    retry: false,
    meta: { silent: true },
  })
  if (branches.isError || !REPO_RE.test(name)) {
    return (
      <div className="flex flex-col gap-1.5">
        <Input aria-label="Branch" spellCheck={false} placeholder="Default branch" className="font-mono" value={value} onChange={(e) => onChange(e.target.value)} />
        {branches.isError && <p className="text-[12.5px] text-fg-muted">{errorMessage(branches.error)}</p>}
      </div>
    )
  }
  const def = branches.data?.defaultBranch
  const shown = value || def || ''
  const list = branches.data?.branches ?? []
  const sorted = def ? [def, ...list.filter((b) => b !== def)] : list
  return (
    <PopoverRoot open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        aria-label="Branch"
        className="flex h-11 min-w-0 flex-1 items-center gap-3 rounded-[10px] px-1 text-left outline-none hover:text-fg focus-visible:ring-2 focus-visible:ring-accent/30"
      >
        <span className={cn('min-w-0 flex-1 truncate text-[15px]', !shown && 'text-fg-subtle')}>{branches.isPending ? 'Loading branches…' : shown || 'Choose a branch'}</span>
        <ChevronDown className="size-4 shrink-0 text-fg-subtle" />
      </PopoverTrigger>
      <PopoverContent className="w-80">
        <Command loop>
          <Command.Input autoFocus placeholder="Find a branch" className="h-12 w-full border-b border-border bg-transparent px-4 text-[14px] outline-none placeholder:text-fg-subtle" />
          <Command.List className="max-h-80 overflow-y-auto p-1.5">
            <Command.Empty className="px-3 py-6 text-center text-[13px] text-fg-muted">No branch matches</Command.Empty>
            {sorted.map((b) => (
              <Command.Item
                key={b}
                value={b}
                onSelect={() => {
                  onChange(b)
                  setOpen(false)
                }}
                className={itemClass}
              >
                <span className="flex w-4 shrink-0 justify-center">{b === shown && <Check className="size-4" />}</span>
                <GitBranch className="size-3.5 shrink-0 text-fg-subtle" />
                <span className="min-w-0 flex-1 truncate font-mono text-[13.5px]">{b}</span>
                {b === def && <span className="shrink-0 rounded-[6px] bg-surface-3 px-1.5 py-0.5 text-[11px] font-medium text-fg-muted">default</span>}
              </Command.Item>
            ))}
          </Command.List>
        </Command>
      </PopoverContent>
    </PopoverRoot>
  )
}
