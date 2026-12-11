import { useQuery } from '@tanstack/react-query'
import { Archive, ArrowUpCircle, Bell, Cloud, GitBranch, KeyRound, ShieldAlert, UserRound } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { EmptyState } from '@/components/ui/EmptyState'
import { InfoTip } from '@/components/ui/InfoTip'
import { cn } from '@/lib/cn'
import { meQuery } from '@/lib/queries'
import { AccountSection } from './AccountSection'
import { ApiTokensSection } from './ApiTokensSection'
import { BackupTargetSection } from './BackupTargetSection'
import { CloudflareSection } from './CloudflareSection'
import { ControlPlaneBackupsCard } from './ControlPlaneBackupsCard'
import { GitHubSection } from './GitHubSection'
import { NotificationsSection } from './NotificationsSection'
import { RecoveryKeyCard } from './RecoveryKeyCard'
import { UpdatesSection } from './UpdatesSection'

type Pane = 'backups' | 'github' | 'cloudflare' | 'notifications' | 'updates' | 'account' | 'tokens'

interface PaneInfo {
  id: Pane
  title: string
  icon: ReactNode
  /** One sentence: what this pane controls (experience.md, "Settings"). */
  summary: string
  ownerOnly: boolean
}

const panes: PaneInfo[] = [
  {
    id: 'backups',
    title: 'Backups',
    icon: <Archive />,
    summary:
      'Database backups, Postgres WAL and bucket contents are encrypted on this server and copied off-site, so they survive the loss of the machine.',
    ownerOnly: true,
  },
  {
    id: 'github',
    title: 'GitHub',
    icon: <GitBranch />,
    summary: 'Build private repositories and deploy on every push, through a GitHub App that belongs to you.',
    ownerOnly: true,
  },
  {
    id: 'cloudflare',
    title: 'Cloudflare',
    icon: <Cloud />,
    summary: 'A Cloudflare API token, so custom domains are set up in one step: Servera shows the DNS change, you confirm, and it can be moved back.',
    ownerOnly: true,
  },
  {
    id: 'notifications',
    title: 'Notifications',
    icon: <Bell />,
    summary: 'Where Servera tells you about failed deploys, crashes, offline servers and full disks.',
    ownerOnly: true,
  },
  {
    id: 'updates',
    title: 'Updates',
    icon: <ArrowUpCircle />,
    summary: 'The version this installation runs, newer releases with their notes, and the command that installs them safely.',
    ownerOnly: true,
  },
  {
    id: 'account',
    title: 'Account',
    icon: <UserRound />,
    summary: 'How you sign in: two-step sign-in with an authenticator app, your password, and the browsers signed in as you.',
    ownerOnly: false,
  },
  {
    id: 'tokens',
    title: 'API Tokens',
    icon: <KeyRound />,
    summary: 'Tokens for the CLI, CI and AI agents, limited to the projects and role you choose.',
    ownerOnly: false,
  },
]

/**
 * Settings: a side list grouped by whose settings they are (the installation's, then yours), and
 * the selected pane as grouped forms. Each pane says what it controls in an (i), not a paragraph.
 */
export function SettingsPage() {
  const me = useQuery(meQuery)
  const isOwner = me.data?.workspaces.some((w) => w.role === 'owner') ?? false
  const visible = panes.filter((p) => isOwner || !p.ownerOnly)
  const fromHash = () => (window.location.hash.slice(1) as Pane) || visible[0]?.id || 'tokens'
  const [pane, setPane] = useState<Pane>(fromHash)
  useEffect(() => {
    const onHash = () => setPane(fromHash())
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  })
  const current = visible.find((p) => p.id === pane) ?? visible[0]
  const groups: Array<[string, PaneInfo[]]> = [
    ['Installation', visible.filter((p) => p.ownerOnly)],
    ['Your account', visible.filter((p) => !p.ownerOnly)],
  ]

  return (
    // The gutter is reserved even when a pane fits, so switching to a long pane (Backups, Account)
    // does not narrow the page by a scrollbar's width and shift it sideways.
    <div className="h-full overflow-y-auto scrollbar-gutter-stable">
      <div className="mx-auto grid max-w-[1240px] grid-cols-[210px_minmax(0,1fr)] gap-14 px-10 pt-8 pb-24">
        <nav aria-label="Settings" className="sticky top-8 self-start">
          <h1 className="sr-only">Settings</h1>
          {groups.map(([title, items]) =>
            items.length === 0 ? null : (
              <div key={title} className="mb-6">
                <h2 className="mb-1.5 px-2.5 text-[11.5px] font-semibold text-fg-subtle">{title}</h2>
                <ul className="flex flex-col gap-0.5">
                  {items.map((p) => {
                    const on = p.id === current?.id
                    return (
                      <li key={p.id}>
                        <a
                          href={`#${p.id}`}
                          aria-current={on ? 'page' : undefined}
                          className={cn(
                            'flex h-8 items-center gap-2.5 rounded-[9px] px-2.5 text-[13.5px] transition-colors [&_svg]:size-4 [&_svg]:stroke-[1.75]',
                            on ? 'bg-surface-2 font-medium text-fg [&_svg]:text-fg' : 'text-fg-muted hover:bg-surface-2/60 hover:text-fg [&_svg]:text-fg-subtle',
                          )}
                        >
                          {p.icon}
                          {p.title}
                        </a>
                      </li>
                    )
                  })}
                </ul>
              </div>
            ),
          )}
        </nav>
        <div className="min-w-0 max-w-[780px]">
          {current ? (
            <div key={current.id} className="animate-rise">
              <header className="mb-7 flex items-center gap-1.5">
                <h2 className="text-[24px] font-bold tracking-tight">{current.title}</h2>
                <InfoTip>{current.summary}</InfoTip>
              </header>
              {/* Sections keep their headings for screen readers; the pane title already says it. */}
              <div className="[&>section>div:first-child]:sr-only [&>div>section>div:first-child]:sr-only">
                {current.id === 'backups' && (
                  <div className="flex flex-col gap-5">
                    <RecoveryKeyCard />
                    <BackupTargetSection />
                    <ControlPlaneBackupsCard />
                  </div>
                )}
                {current.id === 'github' && <GitHubSection />}
                {current.id === 'cloudflare' && <CloudflareSection />}
                {current.id === 'notifications' && <NotificationsSection />}
                {current.id === 'updates' && <UpdatesSection />}
                {current.id === 'account' && <AccountSection />}
                {current.id === 'tokens' && <ApiTokensSection />}
              </div>
            </div>
          ) : (
            <EmptyState
              icon={<ShieldAlert />}
              title="Owners only"
              description="Ask an owner of this Servera installation to manage backups, GitHub and notifications."
            />
          )}
        </div>
      </div>
    </div>
  )
}
