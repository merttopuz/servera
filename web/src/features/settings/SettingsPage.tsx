import { useQuery } from '@tanstack/react-query'
import { Archive, ArrowUpCircle, Bell, Cloud, GitBranch, KeyRound, LayoutGrid, ShieldAlert, UserRound, Users } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { EmptyState } from '@/components/ui/EmptyState'
import { InfoTip } from '@/components/ui/InfoTip'
import { cn } from '@/lib/cn'
import { meQuery } from '@/lib/queries'
import { useWorkspace } from '@/lib/workspace'
import { AccountSection } from './AccountSection'
import { ApiTokensSection } from './ApiTokensSection'
import { BackupTargetSection } from './BackupTargetSection'
import { CloudflareSection } from './CloudflareSection'
import { ControlPlaneBackupsCard } from './ControlPlaneBackupsCard'
import { GitHubSection } from './GitHubSection'
import { MembersSection } from './MembersSection'
import { NotificationsSection } from './NotificationsSection'
import { RecoveryKeyCard } from './RecoveryKeyCard'
import { UpdatesSection } from './UpdatesSection'
import { WorkspaceSection } from './WorkspaceSection'

type Pane = 'workspace' | 'members' | 'backups' | 'github' | 'cloudflare' | 'notifications' | 'updates' | 'account' | 'tokens'

interface PaneInfo {
  id: Pane
  title: string
  icon: ReactNode
  /** One sentence: what this pane controls (experience.md, "Settings"). */
  summary: string
  /** Whose settings: the current workspace's, the installation's (its administrator's) or yours. */
  group: 'workspace' | 'installation' | 'account'
}

const panes: PaneInfo[] = [
  {
    id: 'workspace',
    title: 'General',
    icon: <LayoutGrid />,
    summary: "The workspace's name and logo, and deleting it. Its projects, servers and the installation's settings are not changed here.",
    group: 'workspace',
  },
  {
    id: 'members',
    title: 'Members',
    icon: <Users />,
    summary: 'Who is in this workspace and with which role, and invitations to it.',
    group: 'workspace',
  },
  {
    id: 'backups',
    title: 'Backups',
    icon: <Archive />,
    summary:
      'Database backups, Postgres WAL and bucket contents are encrypted on this server and copied off-site, so they survive the loss of the machine.',
    group: 'installation',
  },
  {
    id: 'github',
    title: 'Git',
    icon: <GitBranch />,
    summary:
      'Build private repositories, deploy on every push and show results beside each commit: through a GitHub App that belongs to you, and GitLab, Gitea or Forgejo with an access token.',
    group: 'installation',
  },
  {
    id: 'cloudflare',
    title: 'Cloudflare',
    icon: <Cloud />,
    summary: 'A Cloudflare API token, so custom domains are set up in one step: Servera shows the DNS change, you confirm, and it can be moved back.',
    group: 'installation',
  },
  {
    id: 'notifications',
    title: 'Notifications',
    icon: <Bell />,
    summary: 'Where Servera tells you about failed deploys, crashes, offline servers and full disks.',
    group: 'installation',
  },
  {
    id: 'updates',
    title: 'Updates',
    icon: <ArrowUpCircle />,
    summary: 'The version this installation runs, newer releases with their notes, and the command that installs them safely.',
    group: 'installation',
  },
  {
    id: 'account',
    title: 'Account',
    icon: <UserRound />,
    summary: 'How you sign in: two-step sign-in with an authenticator app, your password, and the browsers signed in as you.',
    group: 'account',
  },
  {
    id: 'tokens',
    title: 'API Tokens',
    icon: <KeyRound />,
    summary: 'Tokens for the CLI, CI and AI agents, limited to the projects and role you choose.',
    group: 'account',
  },
]

/**
 * Settings: a side list grouped by whose settings they are (the installation's, then yours), and
 * the selected pane as grouped forms. Each pane says what it controls in an (i), not a paragraph.
 */
export function SettingsPage() {
  const me = useQuery(meQuery)
  const isAdmin = me.data?.user.admin ?? false
  const { current: workspace } = useWorkspace()
  const manages = workspace?.role === 'owner' || workspace?.role === 'admin'
  // The workspace's General pane is its owners' and admins'; Members is everyone's in it.
  const visible = panes.filter((p) =>
    p.group === 'installation' ? isAdmin : p.id === 'workspace' ? manages : p.id === 'members' ? !!workspace : true,
  )
  const fromHash = () => (window.location.hash.slice(1) as Pane) || visible[0]?.id || 'tokens'
  const [pane, setPane] = useState<Pane>(fromHash)
  useEffect(() => {
    const onHash = () => setPane(fromHash())
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  })
  const current = visible.find((p) => p.id === pane) ?? visible[0]
  const groups: Array<[string, PaneInfo[]]> = [
    [workspace?.name ?? 'Workspace', visible.filter((p) => p.group === 'workspace')],
    ['Installation', visible.filter((p) => p.group === 'installation')],
    ['Your account', visible.filter((p) => p.group === 'account')],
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
                {current.id === 'workspace' && workspace && <WorkspaceSection key={workspace.id} workspace={workspace} />}
                {current.id === 'members' && workspace && <MembersSection key={workspace.id} workspace={workspace} />}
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
