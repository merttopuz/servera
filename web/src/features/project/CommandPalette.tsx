import * as RD from '@radix-ui/react-dialog'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { Command } from 'cmdk'
import { ArrowLeft, Container, CornerDownLeft, FileCode2, Lock, Rocket, Search } from 'lucide-react'
import { useMemo, useState } from 'react'
import { toast } from 'sonner'
import { ServiceIcon } from '@/components/ServiceIcon'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { ErrorState } from '@/components/ui/EmptyState'
import { Field, Input } from '@/components/ui/Input'
import { Kbd } from '@/components/ui/Kbd'
import { api, errorMessage } from '@/lib/api'
import { repoProvider, repoSource } from '@/lib/github'
import { GitProviderMark } from '@/components/GitProviderMark'
import { useGitHubRepos } from '@/lib/workspace'
import { relativeTime } from '@/lib/format'
import { keys, useTemplates } from '@/lib/queries'
import type { CanvasService, CreateServiceInput, GitHubRepo, Service, Template } from '@/lib/types'
import { StackMark } from '@/components/StackMark'
import { nextFreePosition } from './canvasLayout'

type Mode = 'root' | 'repo' | 'image'

const COPYLEFT_OR_SOURCE_AVAILABLE = /^(GPL|AGPL|SSPL|BSL|BUSL)/i

export function CommandPalette({
  open,
  onOpenChange,
  projectId,
  environmentId,
  services,
  onCreated,
  onSelectService,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  projectId: string
  environmentId: string
  services: CanvasService[]
  onCreated: (serviceId: string, kind: string) => void
  onSelectService: (serviceId: string) => void
}) {
  const [mode, setMode] = useState<Mode>('root')
  const [search, setSearch] = useState('')
  const templates = useTemplates()
  const qc = useQueryClient()

  const navigate = useNavigate()
  const close = () => {
    onOpenChange(false)
    setMode('root')
    setSearch('')
  }

  const create = useMutation({
    meta: { silent: true },
    mutationFn: async ({ input, deploy }: { input: CreateServiceInput; deploy: boolean }): Promise<Service> => {
      const pos = nextFreePosition(services)
      const svc = await api.createService(projectId, { ...input, canvasX: pos.x, canvasY: pos.y })
      if (deploy) {
        try {
          await api.deploy(svc.id, environmentId)
        } catch (err) {
          toast.error(`Service created, but the first deploy failed: ${errorMessage(err)}`)
        }
      }
      return svc
    },
    onSuccess: (svc) => {
      void qc.invalidateQueries({ queryKey: ['canvas', projectId] })
      void qc.invalidateQueries({ queryKey: keys.projects })
      toast.success(`${svc.name} created`)
      close()
      onCreated(svc.id, svc.kind)
    },
    onError: (err) => {
      // Template creations have no form to show the error in.
      if (mode === 'root') toast.error(errorMessage(err))
    },
  })

  const createBucket = () => {
    if (create.isPending) return
    create.mutate({ input: { template: 'bucket' }, deploy: false }) // the server creates the bucket
  }

  const stacks = useQuery({ queryKey: ['stacks'], queryFn: api.stacks, staleTime: Infinity, enabled: open })
  const stack = useMutation({
    meta: { silent: true },
    mutationFn: (key: string) => api.createStack(projectId, key),
    onSuccess: (svcs) => {
      void qc.invalidateQueries({ queryKey: ['canvas', projectId] })
      toast.success(`${svcs.map((s) => s.name).join(' and ')} created`)
      close()
      if (svcs[0]) onCreated(svcs[0].id, svcs[0].kind)
    },
    onError: (err) => toast.error(errorMessage(err)),
  })

  const createTemplate = (t: Template, version?: string) => {
    if (create.isPending) return
    create.mutate({ input: { template: t.key, version }, deploy: false }) // the server deploys templates itself
  }

  return (
    <RD.Root open={open} onOpenChange={(o) => (o ? onOpenChange(true) : close())}>
      <RD.Portal>
        <RD.Overlay className="fixed inset-0 z-50 bg-overlay animate-fade-in" />
        <RD.Content
          className="fixed top-[14vh] left-1/2 z-50 w-[calc(100vw-2rem)] max-w-[640px] -translate-x-1/2 overflow-hidden rounded-[18px] bg-material shadow-pop backdrop-blur-2xl backdrop-saturate-150 animate-scale-in focus:outline-none"
          aria-describedby={undefined}
        >
          <RD.Title className="sr-only">Create a service</RD.Title>
          {mode === 'root' ? (
            <Command label="Command palette" loop className="flex flex-col">
              <div className="flex items-center gap-2 border-b border-border px-3.5">
                <Search className="size-4 text-fg-subtle" aria-hidden />
                <Command.Input
                  autoFocus
                  value={search}
                  onValueChange={setSearch}
                  placeholder="Add an app, database or bucket, or go to a service"
                  className="h-14 flex-1 bg-transparent text-[17px] text-fg placeholder:text-fg-subtle focus:outline-none"
                />
                <Kbd>Esc</Kbd>
              </div>
              <Command.List className="max-h-[min(60vh,440px)] overflow-y-auto p-1.5">
                <Command.Empty className="px-3 py-8 text-center text-[13px] text-fg-muted">No results.</Command.Empty>
                <Group heading="Apps">
                  <Item value="git repository repo github gitlab gitea forgejo" onSelect={() => setMode('repo')}>
                    <Tile>
                      <GitProviderMark provider="git" className="size-4" />
                    </Tile>
                    <span className="flex-1">From a Git Repository</span>
                    <span className="text-xs text-fg-subtle">Builds every push</span>
                  </Item>
                  <Item value="docker image container" onSelect={() => setMode('image')}>
                    <Tile>
                      <Container className="size-4" />
                    </Tile>
                    <span className="flex-1">From a Container Image</span>
                    <span className="text-xs text-fg-subtle">Any registry</span>
                  </Item>
                  <Item
                    value="docker compose yaml yml file import stack"
                    onSelect={() => {
                      close()
                      void navigate({ to: '/import/compose', search: { project: projectId } })
                    }}
                  >
                    <Tile>
                      <FileCode2 className="size-4" />
                    </Tile>
                    <span className="flex-1">From a Docker Compose File</span>
                    <span className="text-xs text-fg-subtle">Every service at once</span>
                  </Item>
                </Group>
                <Group heading="Databases">
                  {templates.isPending && <p className="px-3 py-2 text-[13px] text-fg-muted">Loading templates…</p>}
                  {templates.data?.flatMap((t) => [
                    <Item key={t.key} value={`database ${t.name} ${t.key} ${t.versions?.[0] ?? ''}`} onSelect={() => createTemplate(t)}>
                      <ServiceIcon service={{ template: t.key, icon: t.icon, kind: 'database' }} size="sm" />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate">
                          {t.name}
                          {t.versions?.[0] && <span className="ml-1.5 text-fg-subtle">{t.versions[0]}</span>}
                        </span>
                        <span className="block truncate text-xs text-fg-subtle">{t.description}</span>
                      </span>
                      <Badge tone={COPYLEFT_OR_SOURCE_AVAILABLE.test(t.license) ? 'warning' : 'neutral'}>{t.license}</Badge>
                      {create.isPending && create.variables?.input.template === t.key && !create.variables.input.version && (
                        <span className="text-xs text-fg-muted">Creating…</span>
                      )}
                    </Item>,
                    // Older majors, for apps that need one: offered once the person searches.
                    ...(search.trim()
                      ? (t.versions ?? []).slice(1).map((v) => (
                          <Item key={`${t.key}-${v}`} value={`database ${t.name} ${t.key} ${v}`} onSelect={() => createTemplate(t, v)}>
                            <ServiceIcon service={{ template: t.key, icon: t.icon, kind: 'database' }} size="sm" />
                            <span className="min-w-0 flex-1">
                              <span className="block truncate">
                                {t.name} <span className="text-fg-subtle">{v}</span>
                              </span>
                              <span className="block truncate text-xs text-fg-subtle">An earlier major, for apps that need it</span>
                            </span>
                            {create.isPending && create.variables?.input.version === v && <span className="text-xs text-fg-muted">Creating…</span>}
                          </Item>
                        ))
                      : []),
                  ])}
                </Group>
                <Group heading="Templates">
                  {/* The whole catalog once the person searches; until then a few, so Storage and the
                      services below stay in reach. */}
                  {(search.trim() ? stacks.data : stacks.data?.slice(0, 5))?.map((st) => (
                    <Item key={st.key} value={`template stack ${st.name} ${st.category}`} onSelect={() => !stack.isPending && stack.mutate(st.key)}>
                      <StackMark icon={st.icon} className="size-6" />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate">{st.name}</span>
                        <span className="block truncate text-xs text-fg-subtle">{st.services.map((s) => s.name).join(' + ')} · {st.description}</span>
                      </span>
                      {stack.isPending && stack.variables === st.key && <span className="text-xs text-fg-muted">Creating…</span>}
                    </Item>
                  ))}
                  {!search.trim() && (stacks.data?.length ?? 0) > 5 && (
                    <p className="px-2.5 py-1.5 text-xs text-fg-subtle">Type to search all {stacks.data?.length} templates</p>
                  )}
                </Group>
                <Group heading="Storage">
                  <Item value="bucket s3 object storage files uploads" onSelect={createBucket}>
                    <ServiceIcon service={{ template: 'bucket', icon: 'bucket', kind: 'bucket' }} size="sm" />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate">Bucket</span>
                      <span className="block truncate text-xs text-fg-subtle">
                        S3-compatible object storage, one bucket per environment
                      </span>
                    </span>
                    {create.isPending && create.variables?.input.template === 'bucket' && (
                      <span className="text-xs text-fg-muted">Creating…</span>
                    )}
                  </Item>
                </Group>
                {services.length > 0 && (
                  <Group heading="Go to service">
                    {services.map(({ service, config }) => (
                      <Item
                        key={service.id}
                        value={`go to ${service.name} ${service.id}`}
                        onSelect={() => {
                          close()
                          onSelectService(service.id)
                        }}
                      >
                        <ServiceIcon service={service} source={config.source} size="sm" />
                        <span className="flex-1">{service.name}</span>
                      </Item>
                    ))}
                  </Group>
                )}
              </Command.List>
              <div className="flex items-center gap-3 border-t border-border px-3.5 py-2 text-[11px] text-fg-subtle">
                <span className="flex items-center gap-1">
                  <Kbd>↑</Kbd>
                  <Kbd>↓</Kbd> navigate
                </span>
                <span className="flex items-center gap-1">
                  <Kbd>
                    <CornerDownLeft className="size-3" />
                  </Kbd>{' '}
                  select
                </span>
              </div>
            </Command>
          ) : (
            <SourceForm
              mode={mode}
              pending={create.isPending}
              error={create.error ? errorMessage(create.error) : null}
              onBack={() => {
                create.reset()
                setMode('root')
              }}
              onSubmit={(input) => create.mutate({ input, deploy: true })}
            />
          )}
        </RD.Content>
      </RD.Portal>
    </RD.Root>
  )
}

function Group({ heading, children }: { heading: string; children: React.ReactNode }) {
  return (
    <Command.Group
      heading={heading}
      className="[&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:pt-3 [&_[cmdk-group-heading]]:pb-1.5 [&_[cmdk-group-heading]]:text-[11px] [&_[cmdk-group-heading]]:font-semibold [&_[cmdk-group-heading]]:text-fg-subtle"
    >
      {children}
    </Command.Group>
  )
}

function Item({ value, onSelect, children }: { value: string; onSelect: () => void; children: React.ReactNode }) {
  return (
    <Command.Item
      value={value}
      onSelect={onSelect}
      className="group flex min-h-11 cursor-pointer items-center gap-3 rounded-[10px] px-2.5 py-1.5 text-[14px] text-fg data-[selected=true]:bg-accent data-[selected=true]:text-accent-fg [&[data-selected=true]_.text-fg-subtle]:text-accent-fg/70"
    >
      {children}
    </Command.Item>
  )
}

function Tile({ children }: { children: React.ReactNode }) {
  return (
    <span className="inline-flex size-7 items-center justify-center rounded-[8px] bg-surface-3 text-fg">{children}</span>
  )
}

function SourceForm({
  mode,
  pending,
  error,
  onBack,
  onSubmit,
}: {
  mode: 'repo' | 'image'
  pending: boolean
  error: string | null
  onBack: () => void
  onSubmit: (input: CreateServiceInput) => void
}) {
  const [name, setName] = useState('')
  const [repo, setRepo] = useState('')
  const [branch, setBranch] = useState('')
  const [rootDir, setRootDir] = useState('')
  const [image, setImage] = useState('')
  const isRepo = mode === 'repo'
  const valid = isRepo ? repo.trim().length > 0 : image.trim().length > 0

  return (
    <form
      className="flex flex-col"
      onSubmit={(e) => {
        e.preventDefault()
        if (!valid) return
        onSubmit({
          name: name.trim() || undefined,
          source: isRepo
            ? {
                type: 'repo',
                repo: repo.trim(),
                branch: branch.trim() || undefined,
                rootDir: rootDir.trim() || undefined,
                autoDeploy: true,
              }
            : { type: 'image', image: image.trim(), autoDeploy: false },
        })
      }}
      onKeyDown={(e) => {
        if (e.key === 'Backspace' && (e.target as HTMLInputElement).value === '' && !pending) onBack()
      }}
    >
      <div className="flex items-center gap-2 border-b border-border px-3 py-2.5">
        <button
          type="button"
          onClick={onBack}
          aria-label="Back"
          className="inline-flex size-7 items-center justify-center rounded-md text-fg-muted hover:bg-surface-2 hover:text-fg"
        >
          <ArrowLeft className="size-4" />
        </button>
        <span className="flex items-center gap-2 text-[14px] font-medium">
          {isRepo ? <GitProviderMark provider={repoProvider(repo)} className="size-4" /> : <Container className="size-4 text-[#1d91e6]" />}
          {isRepo ? 'Deploy a Git repository' : 'Deploy a Docker image'}
        </span>
      </div>
      <div className="flex flex-col gap-4 p-4">
        {isRepo ? (
          <>
            <Field label="Repository" htmlFor="cp-repo" hint="Pick one of your repositories, or type GitHub's owner/name or any repository's address.">
              <Input
                id="cp-repo"
                autoFocus
                required
                autoComplete="off"
                spellCheck={false}
                placeholder="Search your repositories or paste an address"
                value={repo}
                onChange={(e) => setRepo(e.target.value)}
              />
            </Field>
            <RepoSuggestions
              query={repo}
              onPick={(r) => {
                setRepo(repoSource(r))
                setBranch((b) => (b ? b : r.defaultBranch))
              }}
            />
            <div className="grid grid-cols-2 gap-3">
              <Field label="Branch" htmlFor="cp-branch" hint="Default branch if empty.">
                <Input id="cp-branch" spellCheck={false} placeholder="main" value={branch} onChange={(e) => setBranch(e.target.value)} />
              </Field>
              <Field label="Root directory" htmlFor="cp-root" hint="For monorepos.">
                <Input id="cp-root" spellCheck={false} placeholder="/" value={rootDir} onChange={(e) => setRootDir(e.target.value)} />
              </Field>
            </div>
          </>
        ) : (
          <Field label="Image" htmlFor="cp-image" hint="Any public image reference, e.g. nginx:1.27 or ghcr.io/owner/app:latest.">
            <Input
              id="cp-image"
              autoFocus
              required
              spellCheck={false}
              placeholder="traefik/whoami:latest"
              value={image}
              onChange={(e) => setImage(e.target.value)}
            />
          </Field>
        )}
        <Field label="Service name" htmlFor="cp-name" hint="Optional. Derived from the repository or image if empty.">
          <Input id="cp-name" maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        {error && <ErrorState message={error} />}
      </div>
      <div className="flex items-center justify-between border-t border-border px-4 py-3">
        <span className="flex items-center gap-1.5 text-xs text-fg-subtle">
          <Rocket className="size-3.5" aria-hidden /> Deploys to the current environment right away.
        </span>
        <Button type="submit" variant="primary" loading={pending} disabled={!valid}>
          Create and Deploy
        </Button>
      </div>
    </form>
  )
}

/** Repositories of the Git servers the workspace may use, filtered by what is typed. Hidden without any. */
function RepoSuggestions({ query, onPick }: { query: string; onPick: (r: GitHubRepo) => void }) {
  const repos = useGitHubRepos()
  const q = query.trim().toLowerCase()
  const matches = useMemo(() => {
    const list = repos.data ?? []
    if (list.some((r) => r.fullName.toLowerCase() === q || repoSource(r).toLowerCase() === q)) return []
    return list
      .filter((r) => !q || r.fullName.toLowerCase().includes(q) || repoSource(r).toLowerCase().includes(q))
      .sort((a, b) => b.pushedAt.localeCompare(a.pushedAt))
      .slice(0, 6)
  }, [repos.data, q])
  if (repos.isPending) return <p className="-mt-2 text-xs text-fg-subtle">Loading your repositories…</p>
  if (repos.isError || matches.length === 0) return null
  return (
    <ul className="-mt-2 overflow-hidden rounded-[12px] bg-surface-2/60" aria-label="Your repositories">
      {matches.map((r) => (
        <li key={repoSource(r)}>
          <button
            type="button"
            onClick={() => onPick(r)}
            className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] hover:bg-surface-2 focus-visible:bg-surface-2 focus-visible:outline-none"
          >
            <GitProviderMark provider={r.provider} className="size-3.5 shrink-0 text-fg-muted" />
            <span className="flex-1 truncate">{r.fullName}</span>
            {r.private && <Lock className="size-3 text-fg-subtle" aria-label="Private" />}
            <span className="text-xs text-fg-subtle">{relativeTime(r.pushedAt)}</span>
          </button>
        </li>
      ))}
    </ul>
  )
}
