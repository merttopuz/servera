import * as DM from '@radix-ui/react-dropdown-menu'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { Check, ChevronsUpDown, Plus, Settings2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/Button'
import { DialogContent, DialogFooter, DialogRoot } from '@/components/ui/Dialog'
import { Field, Input } from '@/components/ui/Input'
import { api, errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { keys, useProjects } from '@/lib/queries'
import type { Workspace } from '@/lib/types'
import { setCurrentWorkspace, useWorkspace } from '@/lib/workspace'

/**
 * The workspace in the bar, as a menu (ADR 0042): switch between workspaces, make one, or open the
 * current one's settings (Settings → Workspace). With a single workspace it still reads as its
 * name; nothing asks anyone to make another.
 */
export function WorkspaceSwitcher() {
  const { current, workspaces } = useWorkspace()
  const projects = useProjects()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [creating, setCreating] = useState(false)
  // Logos only where there are some: a list without any shows names alone, no placeholders.
  const anyLogo = workspaces.some((w) => w.logo)
  const count = (id: string) => (projects.data ?? []).filter((p) => p.workspaceId === id).length
  const manages = current?.role === 'owner' || current?.role === 'admin'

  if (!current) return <span className="truncate text-[15px] font-semibold">Servera</span>
  return (
    <>
      <DM.Root>
        <DM.Trigger
          className={cn(
            '-ml-1.5 flex h-9 max-w-[300px] items-center gap-2.5 rounded-[10px] pr-2 pl-1.5 text-[15px] font-semibold outline-none transition-colors',
            'hover:bg-surface-2 focus-visible:ring-2 focus-visible:ring-accent/30 data-[state=open]:bg-surface-2',
          )}
          aria-label={`Workspace: ${current.name}`}
        >
          <WorkspaceLogo workspace={current} size="sm" />
          <span className="truncate">{current.name}</span>
          <ChevronsUpDown className="size-3.5 shrink-0 text-fg-subtle" aria-hidden />
        </DM.Trigger>
        <DM.Portal>
          <DM.Content
            align="start"
            sideOffset={8}
            className="z-50 w-[320px] rounded-[18px] bg-material p-2 shadow-pop backdrop-blur-2xl backdrop-saturate-150 animate-fade-in"
          >
            <DM.Label className="px-3 pt-2 pb-2 text-[12px] font-medium text-fg-subtle">Workspaces</DM.Label>
            <div className="flex max-h-[min(50vh,360px)] flex-col gap-0.5 overflow-y-auto">
              {workspaces.map((w) => {
                const on = w.id === current.id
                const n = count(w.id)
                return (
                  <DM.Item
                    key={w.id}
                    onSelect={() => setCurrentWorkspace(w.id)}
                    className="flex cursor-default items-center gap-3 rounded-[12px] px-2.5 py-2 outline-none select-none data-[highlighted]:bg-surface-3/80"
                  >
                    {anyLogo && <WorkspaceLogo workspace={w} keepSpace />}
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-[14px] font-medium text-fg">{w.name}</span>
                      <span className="block text-[12px] text-fg-muted">
                        {projects.isSuccess ? `${n} ${n === 1 ? 'project' : 'projects'}` : '\u00a0'}
                      </span>
                    </span>
                    {on && <Check className="size-4 shrink-0 text-fg" aria-label="Current" />}
                  </DM.Item>
                )
              })}
            </div>
            <DM.Separator className="mx-2 my-2 h-px bg-border" />
            <DM.Item
              onSelect={() => setCreating(true)}
              className="flex cursor-default items-center gap-3 rounded-[12px] px-2.5 py-2 text-[14px] font-medium outline-none select-none data-[highlighted]:bg-surface-3/80"
            >
              <span className={cn('flex shrink-0 items-center justify-center text-fg-muted', anyLogo && 'size-9')}>
                <Plus className="size-4" />
              </span>
              New Workspace
            </DM.Item>
            <DM.Item
              // Owners and admins land on its settings; everyone else on its members.
              onSelect={() => void navigate({ to: '/settings', hash: manages ? 'workspace' : 'members' })}
              className="flex cursor-default items-center gap-3 rounded-[12px] px-2.5 py-2 text-[14px] font-medium outline-none select-none data-[highlighted]:bg-surface-3/80"
            >
              <span className={cn('flex shrink-0 items-center justify-center text-fg-muted', anyLogo && 'size-9')}>
                <Settings2 className="size-4" />
              </span>
              Workspace Settings
            </DM.Item>
          </DM.Content>
        </DM.Portal>
      </DM.Root>

      <NameDialog
        open={creating}
        onClose={() => setCreating(false)}
        title="New Workspace"
        description="Keep projects apart: work, side projects, experiments. Servers and settings stay shared."
        submit="Create"
        onSubmit={async (name) => {
          const ws = await api.createWorkspace(name)
          await qc.invalidateQueries({ queryKey: keys.me })
          setCurrentWorkspace(ws.id)
          toast.success(`${ws.name} created`)
        }}
      />
    </>
  )
}

function NameDialog({
  open,
  onClose,
  title,
  description,
  initial = '',
  submit,
  onSubmit,
}: {
  open: boolean
  onClose: () => void
  title: string
  description?: string
  initial?: string
  submit: string
  onSubmit: (name: string) => Promise<void>
}) {
  return (
    <DialogRoot open={open} onOpenChange={(o) => !o && onClose()}>
      {open && (
        <DialogContent title={title} description={description}>
          <NameForm initial={initial} submit={submit} onCancel={onClose} onSubmit={async (n) => {
            await onSubmit(n)
            onClose()
          }} />
        </DialogContent>
      )}
    </DialogRoot>
  )
}

export function NameForm({ initial, submit, onCancel, onSubmit }: { initial: string; submit: string; onCancel: () => void; onSubmit: (name: string) => Promise<void> }) {
  const [name, setName] = useState(initial)
  const run = useMutation({ mutationFn: onSubmit, onError: (e) => toast.error(errorMessage(e)) })
  const trimmed = name.trim()
  const go = (e: FormEvent) => {
    e.preventDefault()
    if (trimmed && trimmed !== initial) run.mutate(trimmed)
  }
  return (
    <form onSubmit={go} className="flex flex-col gap-5">
      <Field label="Name" htmlFor="workspace-name">
        <Input id="workspace-name" autoFocus value={name} maxLength={60} placeholder="Side projects" onChange={(e) => setName(e.target.value)} />
      </Field>
      <DialogFooter>
        <Button variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" variant="primary" loading={run.isPending} disabled={!trimmed || trimmed === initial}>
          {submit}
        </Button>
      </DialogFooter>
    </form>
  )
}

/** A workspace's logo, when it has one; nothing otherwise (keepSpace holds its place in a list). */
export function WorkspaceLogo({ workspace, size = 'md', keepSpace }: { workspace: Workspace; size?: 'sm' | 'md'; keepSpace?: boolean }) {
  const box = size === 'sm' ? 'size-6 rounded-[7px]' : 'size-9 rounded-[10px]'
  if (!workspace.logo) return keepSpace ? <span aria-hidden className={cn('shrink-0', box)} /> : null
  return <img src={workspace.logo} alt="" className={cn('shrink-0 object-cover shadow-[0_0_0_1px_var(--border)]', box)} />
}

