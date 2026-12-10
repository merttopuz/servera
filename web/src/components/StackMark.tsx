import { Layers } from 'lucide-react'
import { cn } from '@/lib/cn'
import { STACK_MARKS } from './stackMarks'

/** A stack's mark, drawn in its colour. */
export function StackMark({ icon, className }: { icon: string; className?: string }) {
  const m = STACK_MARKS[icon]
  if (!m) return <Layers className={cn('text-fg-muted', className)} aria-hidden />
  if (m.full) {
    return <img src={m.src} alt="" aria-hidden draggable={false} className={cn('shrink-0 object-contain logo-lift', className)} />
  }
  return (
    <span
      aria-hidden
      className={cn('inline-block shrink-0', className)}
      style={{
        backgroundColor: m.color,
        maskImage: `url(${JSON.stringify(m.src)})`,
        WebkitMaskImage: `url(${JSON.stringify(m.src)})`,
        maskSize: 'contain',
        WebkitMaskSize: 'contain',
        maskRepeat: 'no-repeat',
        WebkitMaskRepeat: 'no-repeat',
        maskPosition: 'center',
      }}
    />
  )
}
