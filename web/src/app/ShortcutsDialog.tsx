import { DialogContent, DialogRoot } from '@/components/ui/Dialog'
import { Kbd } from '@/components/ui/Kbd'
import { modKey } from '@/lib/platform'

const shortcuts: Array<{ keys: string[]; label: string }> = [
  { keys: [modKey, 'K'], label: 'Add an app, database or bucket, or go to a service' },
  { keys: ['Esc'], label: 'Close the inspector or a dialog' },
  { keys: ['1-7'], label: 'Switch sections in the inspector' },
  { keys: ['?'], label: 'Show keyboard shortcuts' },
]

export function ShortcutsDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  return (
    <DialogRoot open={open} onOpenChange={onOpenChange}>
      <DialogContent title="Keyboard Shortcuts">
        <ul className="flex flex-col divide-y divide-border">
          {shortcuts.map((s) => (
            <li key={s.label} className="flex items-center justify-between gap-4 py-2.5 text-[13px]">
              <span className="text-fg-muted">{s.label}</span>
              <span className="flex shrink-0 gap-1">
                {s.keys.map((k) => (
                  <Kbd key={k}>{k}</Kbd>
                ))}
              </span>
            </li>
          ))}
        </ul>
      </DialogContent>
    </DialogRoot>
  )
}
