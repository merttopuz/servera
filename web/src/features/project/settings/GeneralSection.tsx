import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { DoneButton } from '@/components/ui/DoneButton'
import { CopyField } from '@/components/ui/CopyField'
import { Button } from '@/components/ui/Button'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { Field, Input, Select, Textarea } from '@/components/ui/Input'
import { toast } from 'sonner'
import { api, errorMessage } from '@/lib/api'
import { useFlash } from '@/lib/motion'
import { keys } from '@/lib/queries'
import type { Project } from '@/lib/types'
import { setCurrentWorkspace, useWorkspace } from '@/lib/workspace'
import { SectionHeader } from './SettingsPage'

export function GeneralSection({ project }: { project: Project }) {
  const [name, setName] = useState(project.name)
  const [description, setDescription] = useState(project.description)
  const qc = useQueryClient()
  const [saved, flashSaved] = useFlash()
  const save = useMutation({
    mutationFn: () => api.updateProject(project.id, { name: name.trim(), description }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keys.project(project.id) })
      void qc.invalidateQueries({ queryKey: keys.projects })
      flashSaved()
    },
  })
  const dirty = name.trim() !== project.name || description !== project.description
  return (
    <>
      <SectionHeader title="General" />
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate()
        }}
      >
        <div className="flex flex-col gap-5 rounded-[18px] bg-surface-2/60 p-6">
          <Field label="Name" htmlFor="ps-name">
            <Input id="ps-name" required maxLength={80} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Description" htmlFor="ps-desc">
            <Textarea id="ps-desc" rows={3} value={description} onChange={(e) => setDescription(e.target.value)} />
          </Field>
          <Field label="Project ID" htmlFor="ps-id">
            <CopyField id="ps-id" value={project.id} label="Copy project ID" />
          </Field>
        </div>
        <div className="flex justify-end">
          <DoneButton type="submit" variant="primary" disabled={!saved && (!dirty || !name.trim())} loading={save.isPending} done={saved} doneLabel="Saved">
            Save Changes
          </DoneButton>
        </div>
      </form>
      <MoveProject project={project} />
    </>
  )
}

/**
 * Move to another workspace (ADR 0042): offered once the user has another workspace they
 * administer. Nothing the project runs changes; only who sees it.
 */
function MoveProject({ project }: { project: Project }) {
  const { workspaces } = useWorkspace()
  const targets = workspaces.filter((w) => w.id !== project.workspaceId && (w.role === 'owner' || w.role === 'admin'))
  const [to, setTo] = useState('')
  const [confirm, setConfirm] = useState(false)
  const qc = useQueryClient()
  const target = targets.find((w) => w.id === to)
  const move = useMutation({
    mutationFn: () => api.moveProject(project.id, to),
    onSuccess: async () => {
      setCurrentWorkspace(to)
      await Promise.all([qc.invalidateQueries({ queryKey: keys.project(project.id) }), qc.invalidateQueries({ queryKey: keys.projects })])
      setConfirm(false)
      setTo('')
      toast.success(`${project.name} moved to ${target?.name}`)
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  if (targets.length === 0) return null
  const here = workspaces.find((w) => w.id === project.workspaceId)
  return (
    <div className="mt-8 flex flex-col gap-4">
      <h3 className="text-[15px] font-semibold">Workspace</h3>
      <div className="flex flex-col gap-4 rounded-[18px] bg-surface-2/60 p-6">
        <p className="text-[13px] text-fg-muted">
          In <span className="font-medium text-fg">{here?.name ?? 'another workspace'}</span>. Moving it changes who can see it; its
          services, domains and data stay as they are.
        </p>
        <div className="flex items-center gap-3">
          <Select aria-label="Move to workspace" value={to} onChange={(e) => setTo(e.target.value)} className="max-w-xs">
            <option value="">Choose a workspace…</option>
            {targets.map((w) => (
              <option key={w.id} value={w.id}>
                {w.name}
              </option>
            ))}
          </Select>
          <Button variant="outline" disabled={!to} onClick={() => setConfirm(true)}>
            Move
          </Button>
        </div>
      </div>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={`Move ${project.name} to ${target?.name}?`}
        description="Its services, domains, volumes and deployments stay as they are; people in that workspace will see it."
        confirmLabel="Move"
        loading={move.isPending}
        onConfirm={() => move.mutate()}
      />
    </div>
  )
}
