import { useState } from 'react'
import { cn } from '@/lib/cn'

/**
 * A GitHub account's avatar, from github.com/<login>.png. An organization's is a rounded square, a
 * person's a circle, as GitHub draws them; when it cannot be loaded, the account's initial stands in.
 * Its size is `px` (40 by default), set inline: a size class passed in would race the default one,
 * as cn joins classes without merging them.
 */
export function GitHubAvatar({ login, organization, px = 40, className }: { login: string; organization?: boolean; px?: number; className?: string }) {
  const [broken, setBroken] = useState(false)
  const shape = organization ? (px <= 24 ? 'rounded-[5px]' : 'rounded-[9px]') : 'rounded-full'
  const size = { width: px, height: px, fontSize: Math.round(px * 0.38) }
  if (broken || !login) {
    return (
      <span
        aria-hidden
        style={size}
        className={cn('inline-flex shrink-0 items-center justify-center bg-surface-3 font-semibold text-fg-muted', shape, className)}
      >
        {login.slice(0, 1).toUpperCase()}
      </span>
    )
  }
  return (
    <img
      src={`https://github.com/${encodeURIComponent(login)}.png?size=96`}
      alt=""
      draggable={false}
      onError={() => setBroken(true)}
      style={size}
      className={cn('shrink-0 object-cover', shape, className)}
    />
  )
}
