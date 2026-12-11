import { useQuery } from '@tanstack/react-query'
import { Command } from 'cmdk'
import { Check, ChevronDown, GitBranch, Lock } from 'lucide-react'
import { useState } from 'react'
import { Input } from '@/components/ui/Input'
import { PopoverContent, PopoverRoot, PopoverTrigger } from '@/components/ui/Popover'
import { api, errorMessage } from '@/lib/api'
import { useGitHubRepos, useWorkspace } from '@/lib/workspace'
import { cn } from '@/lib/cn'
import { relativeTime } from '@/lib/format'
import { GitProviderMark } from '@/components/GitProviderMark'
import { isRepoRef, repoLabel, repoName, repoProvider, repoSource } from '@/lib/github'

const itemClass =
  'flex h-10 cursor-default items-center gap-2.5 rounded-[8px] px-2.5 text-[14px] outline-none select-none data-[selected=true]:bg-surface-3'


/**
 * The repositories of the GitHub accounts and Git servers the workspace may use (ADR 0042, 0044),
 * newest activity first, searched as you type. A public repository it cannot list is taken as
 * typed: owner/name on GitHub, or any server's address.
 */
export function RepoPicker({ value, onChange }: { value: string; onChange: (repo: string, defaultBranch?: string) => void }) {
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState('')
  const repos = useGitHubRepos()
  const list = [...(repos.data ?? [])].sort((a, b) => b.pushedAt.localeCompare(a.pushedAt))
  const typed = repoName(q)
  const same = (a: string, b: string) => repoName(a).toLowerCase() === repoName(b).toLowerCase()
  const custom = isRepoRef(typed) && !list.some((r) => same(repoSource(r), typed))
  const current = list.find((r) => same(repoSource(r), value))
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
        <GitProviderMark provider={current?.provider ?? repoProvider(value)} className="size-5 shrink-0" />
        <span className={cn('min-w-0 flex-1 truncate text-[14px]', !value && 'text-fg-subtle')}>{value ? repoLabel(value) : 'Choose a repository'}</span>
        <ChevronDown className="size-4 shrink-0 text-fg-subtle" />
      </PopoverTrigger>
      <PopoverContent className="w-[var(--radix-popover-trigger-width)] min-w-80">
        <Command loop>
          <Command.Input
            autoFocus
            value={q}
            onValueChange={setQ}
            placeholder="Search, or paste a repository's address"
            className="h-12 w-full border-b border-border bg-transparent px-4 text-[14px] outline-none placeholder:text-fg-subtle"
          />
          <Command.List className="max-h-80 overflow-y-auto p-1.5">
            {repos.isError && (
              <p className="px-2.5 pt-2 pb-1.5 text-[12.5px] leading-relaxed text-fg-muted">
                Connect GitHub or another Git server (Settings → Git) to list your repositories. A public one can be pasted by its address.
              </p>
            )}
            {custom && (
              <Command.Item value={`custom:${typed}`} onSelect={() => pick(typed)} className={itemClass}>
                <GitProviderMark provider={repoProvider(typed)} className="size-4 shrink-0 text-fg-muted" />
                <span className="min-w-0 flex-1 truncate">
                  Use <span className="font-medium">{repoLabel(typed)}</span>
                </span>
              </Command.Item>
            )}
            {list.map((r) => {
              const src = repoSource(r)
              return (
                <Command.Item key={src} value={`${r.fullName} ${r.connection ?? ''} ${src}`} onSelect={() => pick(src, r.defaultBranch)} className={itemClass}>
                  <span className="flex w-4 shrink-0 justify-center">{same(src, value) && <Check className="size-4" />}</span>
                  <GitProviderMark provider={r.provider} className="size-4 shrink-0 text-fg-muted" />
                  <span className="min-w-0 flex-1 truncate">{r.fullName}</span>
                  {r.private && <Lock className="size-3.5 shrink-0 text-fg-subtle" aria-label="Private" />}
                  <span className="shrink-0 text-[12px] text-fg-subtle">{relativeTime(r.pushedAt)}</span>
                </Command.Item>
              )
            })}
            {repos.isPending && <p className="px-3 py-6 text-center text-[13px] text-fg-muted">Loading repositories…</p>}
            {!repos.isPending && (
              <Command.Empty className="px-3 py-6 text-center text-[13px] text-fg-muted">No repository matches. Paste its address.</Command.Empty>
            )}
          </Command.List>
        </Command>
      </PopoverContent>
    </PopoverRoot>
  )
}

/**
 * The repository's branches, read from its Git server, default one marked. When they cannot be
 * read (no access, no network), the branch is typed instead.
 */
export function BranchPicker({ repo, value, onChange }: { repo: string; value: string; onChange: (branch: string) => void }) {
  const [open, setOpen] = useState(false)
  const name = repoName(repo)
  const { current } = useWorkspace()
  const branches = useQuery({
    queryKey: ['github', 'branches', name, current?.id ?? ''],
    queryFn: () => api.githubBranches(name, current?.id as string),
    enabled: isRepoRef(name) && !!current,
    staleTime: 60_000,
    retry: false,
    meta: { silent: true },
  })
  if (branches.isError || !isRepoRef(name)) {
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
