import { ChevronRight } from 'lucide-react'

/**
 * The technical detail of an error, folded away behind a question that says what it is: the screen
 * says what happened in words, and this keeps the exact message for support or debugging.
 */
export function ErrorDetails({ text, label = 'Why it failed' }: { text: string; label?: string }) {
  return (
    <details className="group text-center">
      <summary className="inline-flex cursor-pointer list-none items-center gap-1 text-[12.5px] text-fg-muted hover:text-fg [&::-webkit-details-marker]:hidden">
        {label}
        <ChevronRight className="size-3.5 transition-transform group-open:rotate-90" aria-hidden />
      </summary>
      <p className="mt-2 rounded-[10px] text-left font-mono text-[11.5px] leading-relaxed [overflow-wrap:anywhere] text-fg-subtle">{text}</p>
    </details>
  )
}
