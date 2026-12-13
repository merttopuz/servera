import * as RD from '@radix-ui/react-dialog'
import { AlertTriangle, Trash2 } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { cn } from '@/lib/cn'
import { Button } from './Button'
import { Input } from './Input'

/**
 * An alert, the way macOS asks before something important: a symbol, a question, what will
 * happen, and two equal buttons. With `confirmText`, the name must be typed first.
 */
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  icon,
  children,
  confirmLabel,
  confirmText,
  danger,
  loading,
  onConfirm,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: ReactNode
  description?: ReactNode
  children?: ReactNode
  confirmLabel: string
  confirmText?: string
  danger?: boolean
  /** Replaces the symbol (a bin for destructive alerts, a warning otherwise). */
  icon?: ReactNode
  loading?: boolean
  onConfirm: () => void
}) {
  const [typed, setTyped] = useState('')
  const ok = !confirmText || typed === confirmText
  function change(o: boolean) {
    if (!o) setTyped('') // Cancel too: a dialog opened again asks for the name again
    onOpenChange(o)
  }
  return (
    <RD.Root open={open} onOpenChange={change}>
      <RD.Portal>
        <RD.Overlay className="fixed inset-0 z-50 bg-overlay backdrop-blur-[6px] animate-fade-in" />
        <RD.Content
          className="fixed top-[22vh] left-1/2 z-50 w-[calc(100vw-2rem)] max-w-[400px] -translate-x-1/2 rounded-[24px] bg-surface p-7 text-center shadow-pop animate-scale-in focus:outline-none"
          onOpenAutoFocus={(e) => {
            const field = (e.currentTarget as HTMLElement | null)?.querySelector<HTMLElement>('input')
            if (field) {
              e.preventDefault()
              field.focus()
            }
          }}
        >
          <div
            aria-hidden
            className={cn(
              'mx-auto flex size-14 items-center justify-center rounded-full [&>svg]:size-6',
              danger ? 'bg-danger-soft text-danger' : 'bg-surface-2 text-fg',
            )}
          >
            {icon ?? (danger ? <Trash2 /> : <AlertTriangle />)}
          </div>
          <RD.Title className="mt-5 text-[19px] leading-snug font-bold">{title}</RD.Title>
          {description ? (
            <RD.Description className="mt-2 text-[13.5px] leading-relaxed text-fg-muted">{description}</RD.Description>
          ) : (
            <RD.Description className="sr-only">{typeof title === 'string' ? title : 'Confirm'}</RD.Description>
          )}
          <form
            className="mt-6 text-left"
            onSubmit={(e) => {
              e.preventDefault()
              if (ok) onConfirm()
            }}
          >
            {children}
            {confirmText && (
              <label className="block">
                <span className="mb-2 block text-center text-[12.5px] text-fg-muted">
                  Type <span className="font-mono font-medium text-fg">{confirmText}</span> to confirm
                </span>
                <Input autoComplete="off" value={typed} onChange={(e) => setTyped(e.target.value)} className="h-10 text-center" />
              </label>
            )}
            <div className="mt-6 grid grid-cols-2 gap-3">
              <Button className="h-10" onClick={() => change(false)}>
                Cancel
              </Button>
              <Button type="submit" className="h-10" variant={danger ? 'danger' : 'primary'} disabled={!ok} loading={loading}>
                {confirmLabel}
              </Button>
            </div>
          </form>
        </RD.Content>
      </RD.Portal>
    </RD.Root>
  )
}
