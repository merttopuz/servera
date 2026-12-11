import * as DM from '@radix-ui/react-dropdown-menu'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Check, ChevronsUpDown, ImagePlus, Plus, Settings2, Trash2 } from 'lucide-react'
import { useRef, useState, type FormEvent } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/Button'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { DialogContent, DialogFooter, DialogRoot } from '@/components/ui/Dialog'
import { Field, Input } from '@/components/ui/Input'
import { TabsContent, TabsList, TabsRoot, TabsTrigger } from '@/components/ui/Tabs'
import { MembersPane } from './MembersPane'
import { api, errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { keys, useProjects } from '@/lib/queries'
import type { Workspace } from '@/lib/types'
import { setCurrentWorkspace, useWorkspace } from '@/lib/workspace'

/**
 * The workspace in the bar, as a menu (ADR 0042): switch between workspaces, make one, rename or
 * delete the current one. With a single workspace it still reads as its name; nothing asks anyone
 * to make another.
 */
export function WorkspaceSwitcher() {
  const { current, workspaces } = useWorkspace()
  const projects = useProjects()
  const qc = useQueryClient()
  const [dialog, setDialog] = useState<'new' | 'settings' | 'delete'>()
  // Logos only where there are some: a list without any shows names alone, no placeholders.
  const anyLogo = workspaces.some((w) => w.logo)
  const count = (id: string) => (projects.data ?? []).filter((p) => p.workspaceId === id).length
  // Deleting is offered for an empty workspace the user owns, and never for their last one.
  const canDelete = current?.role === 'owner' && workspaces.length > 1 && projects.isSuccess && count(current.id) === 0
  const refresh = () => qc.invalidateQueries({ queryKey: keys.me })

  const remove = useMutation({
    mutationFn: (id: string) => api.deleteWorkspace(id),
    onSuccess: async (_, id) => {
      const next = workspaces.find((w) => w.id !== id)
      if (next) setCurrentWorkspace(next.id)
      await refresh()
      setDialog(undefined)
      toast.success('Workspace deleted')
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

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
              onSelect={() => setDialog('new')}
              className="flex cursor-default items-center gap-3 rounded-[12px] px-2.5 py-2 text-[14px] font-medium outline-none select-none data-[highlighted]:bg-surface-3/80"
            >
              <span className={cn('flex shrink-0 items-center justify-center text-fg-muted', anyLogo && 'size-9')}>
                <Plus className="size-4" />
              </span>
              New Workspace
            </DM.Item>
            <div className="mt-1 flex gap-1 px-1 pb-0.5">
                  <DM.Item
                    onSelect={() => setDialog('settings')}
                    className="flex h-8 flex-1 cursor-default items-center justify-center gap-1.5 rounded-[9px] text-[12.5px] text-fg-muted outline-none select-none data-[highlighted]:bg-surface-3/80 data-[highlighted]:text-fg"
                  >
                    <Settings2 className="size-3.5" /> Settings
                  </DM.Item>
                {canDelete && (
                  <DM.Item
                    onSelect={() => setDialog('delete')}
                    className="flex h-8 flex-1 cursor-default items-center justify-center gap-1.5 rounded-[9px] text-[12.5px] text-danger outline-none select-none data-[highlighted]:bg-danger-soft"
                  >
                    <Trash2 className="size-3.5" /> Delete
                  </DM.Item>
                )}
            </div>
          </DM.Content>
        </DM.Portal>
      </DM.Root>

      <NameDialog
        open={dialog === 'new'}
        onClose={() => setDialog(undefined)}
        title="New Workspace"
        description="Keep projects apart: work, side projects, experiments. Servers and settings stay shared."
        submit="Create"
        onSubmit={async (name) => {
          const ws = await api.createWorkspace(name)
          await refresh()
          setCurrentWorkspace(ws.id)
          toast.success(`${ws.name} created`)
        }}
      />
      <WorkspaceSettings open={dialog === 'settings'} onClose={() => setDialog(undefined)} workspace={current} onChanged={refresh} />
      <ConfirmDialog
        open={dialog === 'delete'}
        onOpenChange={(o) => !o && setDialog(undefined)}
        title={`Delete ${current.name}?`}
        description="It has no projects. Deleting it cannot be undone."
        confirmLabel="Delete"
        danger
        loading={remove.isPending}
        onConfirm={() => remove.mutate(current.id)}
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

function NameForm({ initial, submit, onCancel, onSubmit }: { initial: string; submit: string; onCancel: () => void; onSubmit: (name: string) => Promise<void> }) {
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
function WorkspaceLogo({ workspace, size = 'md', keepSpace }: { workspace: Workspace; size?: 'sm' | 'md'; keepSpace?: boolean }) {
  const box = size === 'sm' ? 'size-6 rounded-[7px]' : 'size-9 rounded-[10px]'
  if (!workspace.logo) return keepSpace ? <span aria-hidden className={cn('shrink-0', box)} /> : null
  return <img src={workspace.logo} alt="" className={cn('shrink-0 object-cover shadow-[0_0_0_1px_var(--border)]', box)} />
}

/** A square PNG of the image's centre, 256 pixels a side: what the server keeps as the logo. */
async function squareLogo(file: File): Promise<Blob> {
  const url = URL.createObjectURL(file)
  try {
    const img = new Image()
    img.src = url
    await img.decode()
    const side = Math.min(img.naturalWidth, img.naturalHeight)
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 256
    const ctx = canvas.getContext('2d')
    if (!ctx || side === 0) throw new Error('This image cannot be read.')
    ctx.imageSmoothingQuality = 'high'
    ctx.drawImage(img, (img.naturalWidth - side) / 2, (img.naturalHeight - side) / 2, side, side, 0, 0, 256, 256)
    return await new Promise<Blob>((resolve, reject) => canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('This image cannot be read.'))), 'image/png'))
  } catch {
    throw new Error('This image cannot be read. Choose a PNG, JPEG or WebP file.')
  } finally {
    URL.revokeObjectURL(url)
  }
}

/** The current workspace's settings: its name and logo (owners and admins), and its members. */
function WorkspaceSettings({ open, onClose, workspace, onChanged }: { open: boolean; onClose: () => void; workspace: Workspace; onChanged: () => Promise<unknown> }) {
  const canManage = workspace.role === 'owner' || workspace.role === 'admin'
  return (
    <DialogRoot open={open} onOpenChange={(o) => !o && onClose()}>
      {open && (
        <DialogContent title={workspace.name} size="lg">
          <TabsRoot defaultValue={canManage ? 'general' : 'members'}>
            <TabsList label="Workspace settings" className="mb-5">
              {canManage && <TabsTrigger value="general">General</TabsTrigger>}
              <TabsTrigger value="members">Members</TabsTrigger>
            </TabsList>
            {canManage && (
              <TabsContent value="general" className="flex flex-col gap-6 outline-none">
                <LogoField workspace={workspace} onChanged={onChanged} />
                <NameForm
                  initial={workspace.name}
                  submit="Save"
                  onCancel={onClose}
                  onSubmit={async (name) => {
                    await api.renameWorkspace(workspace.id, name)
                    await onChanged()
                    onClose()
                  }}
                />
              </TabsContent>
            )}
            <TabsContent value="members" className="outline-none">
              <MembersPane workspace={workspace} onLeft={onClose} />
            </TabsContent>
          </TabsRoot>
        </DialogContent>
      )}
    </DialogRoot>
  )
}

function LogoField({ workspace, onChanged }: { workspace: Workspace; onChanged: () => Promise<unknown> }) {
  const input = useRef<HTMLInputElement>(null)
  const upload = useMutation({
    mutationFn: async (file: File) => api.setWorkspaceLogo(workspace.id, await squareLogo(file)),
    onSuccess: () => onChanged(),
    onError: (e) => toast.error(errorMessage(e)),
  })
  const remove = useMutation({
    mutationFn: () => api.deleteWorkspaceLogo(workspace.id),
    onSuccess: () => onChanged(),
    onError: (e) => toast.error(errorMessage(e)),
  })
  return (
    <div className="flex items-center gap-4">
      {workspace.logo ? (
        <img src={workspace.logo} alt="" className="size-16 shrink-0 rounded-[14px] object-cover shadow-[0_0_0_1px_var(--border)]" />
      ) : (
        <button
          type="button"
          onClick={() => input.current?.click()}
          aria-label="Upload a logo"
          className="flex size-16 shrink-0 items-center justify-center rounded-[14px] text-fg-subtle shadow-[inset_0_0_0_1.5px_var(--border-strong)] transition-colors hover:bg-surface-2 hover:text-fg-muted"
        >
          <ImagePlus className="size-5" />
        </button>
      )}
      <div className="min-w-0 flex-1">
        <p className="text-[13.5px] font-medium">Logo</p>
        <p className="mt-0.5 text-[12.5px] text-fg-muted">Square, shown next to the name. Any image is cropped to its centre.</p>
        <div className="mt-2 flex gap-2">
          <Button size="sm" variant="outline" loading={upload.isPending} onClick={() => input.current?.click()}>
            {workspace.logo ? 'Replace…' : 'Upload…'}
          </Button>
          {workspace.logo && (
            <Button size="sm" variant="ghost" loading={remove.isPending} onClick={() => remove.mutate()}>
              Remove
            </Button>
          )}
        </div>
      </div>
      <input
        ref={input}
        type="file"
        accept="image/png,image/jpeg,image/webp,image/gif,image/avif"
        className="hidden"
        onChange={(e) => {
          const f = e.target.files?.[0]
          e.target.value = ''
          if (f) upload.mutate(f)
        }}
      />
    </div>
  )
}
