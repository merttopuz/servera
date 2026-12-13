import { useMutation, useQueryClient } from '@tanstack/react-query'
import { TriangleAlert } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { ConfirmDialog } from '@/components/ui/ConfirmDialog'
import { ErrorDetails } from '@/components/ui/ErrorDetails'
import { api, errorMessage, finalBackupFailure } from '@/lib/api'
import { keys } from '@/lib/queries'
import type { Service } from '@/lib/types'

type Deleted = Pick<Service, 'id' | 'name' | 'kind'>

/**
 * Deletes a service once its name is typed. A database is backed up first; when that backup fails,
 * nothing is deleted, and the dialog says why and offers to delete without it, knowingly.
 */
export function DeleteServiceDialog({
  service,
  projectId,
  open,
  onOpenChange,
  onDeleted,
}: {
  service: Deleted | null
  projectId: string
  open: boolean
  onOpenChange: (open: boolean) => void
  onDeleted?: () => void
}) {
  const qc = useQueryClient()
  const [backupFailed, setBackupFailed] = useState<string | null>(null)
  const del = useMutation({
    mutationFn: ({ s, skipFinalBackup }: { s: Deleted; skipFinalBackup: boolean }) => api.deleteService(s.id, s.name, skipFinalBackup),
    meta: { silent: true }, // the dialog shows a failure itself
    onError: (err) => setBackupFailed(finalBackupFailure(err)),
    onSuccess: (_d, { s }) => {
      change(false)
      toast.success(`${s.name} deleted`)
      onDeleted?.()
      void qc.invalidateQueries({ queryKey: keys.projectCanvases(projectId) })
      void qc.invalidateQueries({ queryKey: keys.projects })
    },
  })
  function change(o: boolean) {
    onOpenChange(o)
    if (!o) {
      setBackupFailed(null)
      del.reset()
    }
  }
  const isDatabase = service?.kind === 'database'

  // After a failed final backup the dialog becomes another question: delete anyway, knowing what
  // is lost. The name was typed already, so it is not asked again.
  return backupFailed ? (
    <ConfirmDialog
      open={open}
      onOpenChange={change}
      icon={<TriangleAlert />}
      title={`${service?.name} couldn't be backed up`}
      description={
        <>
          Nothing was deleted, and earlier backups are kept.
          <span className="mt-2 block font-medium text-danger">Deleting it now loses every change since its last backup.</span>
        </>
      }
      confirmLabel="Delete Without Backup"
      danger
      loading={del.isPending}
      onConfirm={() => service && del.mutate({ s: service, skipFinalBackup: true })}
    >
      <ErrorDetails text={backupFailed} />
    </ConfirmDialog>
  ) : (
    <ConfirmDialog
      open={open}
      onOpenChange={change}
      title={`Delete ${service?.name}?`}
      description={isDatabase ? 'A final backup is taken first. Large databases take a while.' : 'Running deployments stop in every environment.'}
      confirmLabel="Delete Service"
      confirmText={service?.name}
      danger
      loading={del.isPending}
      onConfirm={() => service && del.mutate({ s: service, skipFinalBackup: false })}
    >
      {del.error && (
        <p className="text-center text-[12.5px] text-danger" role="alert">
          {errorMessage(del.error)}
        </p>
      )}
    </ConfirmDialog>
  )
}
