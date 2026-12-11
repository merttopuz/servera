import { KeyRound } from 'lucide-react'
import { GitHubAvatar } from '@/components/GitHubAvatar'
import { GitProviderMark } from '@/components/GitProviderMark'
import { CheckboxMark } from '@/components/ui/Checkbox'
import { cn } from '@/lib/cn'
import type { GitHubAccount } from '@/lib/githubAccounts'

/** An account's mark: its GitHub avatar, or a key for the static token. */
export function GitHubAccountMark({ account, px = 28 }: { account: GitHubAccount; px?: number }) {
  if (account.provider) {
    return (
      <span style={{ width: px, height: px }} className="flex shrink-0 items-center justify-center rounded-[8px] bg-surface-3 text-fg">
        <GitProviderMark provider={account.provider} className="size-[55%]" />
      </span>
    )
  }
  if (account.id === '@token') {
    return (
      <span style={{ width: px, height: px }} className="flex shrink-0 items-center justify-center rounded-full bg-surface-3 text-fg-muted">
        <KeyRound className="size-3.5" />
      </span>
    )
  }
  return <GitHubAvatar login={account.label} organization={account.org} px={px} />
}

/** A list of accounts, each a checkbox row: which ones a workspace may use. */
export function GitHubAccountChecklist({
  accounts,
  isOn,
  onToggle,
  disabled,
}: {
  accounts: GitHubAccount[]
  isOn: (id: string) => boolean
  onToggle: (id: string) => void
  disabled?: boolean
}) {
  return (
    <ul className="divide-y divide-border overflow-hidden rounded-[14px] bg-surface-2/60 shadow-[inset_0_0_0_1px_var(--border)]">
      {accounts.map((a) => {
        const on = isOn(a.id)
        return (
          <li key={a.id}>
            <button
              type="button"
              role="checkbox"
              aria-checked={on}
              disabled={disabled}
              onClick={() => onToggle(a.id)}
              className={cn('flex w-full items-center gap-3 px-3.5 py-2.5 text-left transition-colors hover:bg-surface-3/50', disabled && 'opacity-60')}
            >
              <CheckboxMark checked={on} />
              <GitHubAccountMark account={a} />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[13.5px] font-medium">{a.label}</span>
                <span className="block truncate text-[12px] text-fg-muted">{a.detail}</span>
              </span>
            </button>
          </li>
        )
      })}
    </ul>
  )
}
