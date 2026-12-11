import { useNavigate } from '@tanstack/react-router'
import { GitPullRequest, KeyRound, Layers, Settings2, SlidersHorizontal, TriangleAlert, Webhook } from 'lucide-react'
import type { ReactNode } from 'react'
import { projectSettingsRoute, type ProjectSection } from '@/app/router'
import { ErrorState } from '@/components/ui/EmptyState'
import { InfoTip } from '@/components/ui/InfoTip'
import { SkeletonRows } from '@/components/ui/Skeleton'
import { errorMessage } from '@/lib/api'
import { cn } from '@/lib/cn'
import { useProject } from '@/lib/queries'
import { DangerSection } from './DangerSection'
import { EnvironmentsSection } from './EnvironmentsSection'
import { GeneralSection } from './GeneralSection'
import { PreviewsSection } from './PreviewsSection'
import { SharedVariablesSection } from './SharedVariablesSection'
import { TokensSection } from './TokensSection'
import { WebhooksSection } from './WebhooksSection'

const NAV: Array<{ id: ProjectSection; label: string; icon: ReactNode; danger?: boolean }> = [
  { id: 'general', label: 'General', icon: <Settings2 /> },
  { id: 'variables', label: 'Shared Variables', icon: <SlidersHorizontal /> },
  { id: 'environments', label: 'Environments', icon: <Layers /> },
  { id: 'previews', label: 'Previews', icon: <GitPullRequest /> },
  { id: 'tokens', label: 'Tokens', icon: <KeyRound /> },
  { id: 'webhooks', label: 'Webhooks', icon: <Webhook /> },
  { id: 'danger', label: 'Danger Zone', icon: <TriangleAlert />, danger: true },
]

/** A section's title, with an (i) for what it would otherwise explain in text, and its action. */
export function SectionHeader({ title, info, action }: { title: string; info?: ReactNode; action?: ReactNode }) {
  return (
    <header className="mb-8 flex items-center gap-2">
      <h1 className="text-[24px] leading-tight font-bold tracking-tight">{title}</h1>
      {info && <InfoTip>{info}</InfoTip>}
      {action && <div className="ml-auto">{action}</div>}
    </header>
  )
}

/** One page per settings section; the list on the left is the table of contents. */
export function SettingsPage() {
  const { projectId } = projectSettingsRoute.useParams()
  const search = projectSettingsRoute.useSearch()
  const navigate = useNavigate()
  const project = useProject(projectId)
  const section = search.section ?? 'general'
  const environments = project.data?.environments ?? []
  const env =
    environments.find((e) => e.id === search.env) ?? environments.find((e) => e.slug === 'production') ?? environments[0]

  let body: ReactNode = <SkeletonRows rows={4} />
  if (project.isError) body = <ErrorState message={errorMessage(project.error)} onRetry={() => void project.refetch()} />
  else if (project.data && env) {
    const p = project.data.project
    body = {
      general: <GeneralSection project={p} />,
      variables: <SharedVariablesSection projectId={p.id} environments={environments} initial={env} />,
      environments: <EnvironmentsSection projectId={p.id} environments={environments} current={env} />,
      previews: <PreviewsSection projectId={p.id} environments={environments} />,
      tokens: <TokensSection projectId={p.id} />,
      webhooks: <WebhooksSection projectId={p.id} environments={environments} />,
      danger: <DangerSection project={p} environmentId={env.id} />,
    }[section]
  }

  return (
    <div className="flex h-full">
      <nav aria-label="Project settings" className="flex w-56 shrink-0 flex-col gap-0.5 border-r border-border p-3 pt-6">
        {NAV.map((n) => (
          <button
            key={n.id}
            type="button"
            aria-current={section === n.id ? 'page' : undefined}
            onClick={() =>
              void navigate({ to: '/projects/$projectId/settings', params: { projectId }, search: { env: search.env, section: n.id } })
            }
            className={cn(
              'flex h-9 items-center gap-2.5 rounded-[9px] px-2.5 text-left text-[13.5px] transition-colors [&>svg]:size-4',
              n.danger && 'mt-auto',
              section === n.id
                ? n.danger
                  ? 'bg-danger-soft font-medium text-danger'
                  : 'bg-surface-2 font-medium text-fg'
                : n.danger
                  ? 'text-danger/80 hover:bg-danger-soft/60 hover:text-danger'
                  : 'text-fg-muted hover:bg-surface-2/60 hover:text-fg',
            )}
          >
            {n.icon}
            {n.label}
          </button>
        ))}
      </nav>
      {/* The gutter is kept on every section, so a long one (Environments, Tokens) does not narrow
          the page by a scrollbar's width and move it sideways, as in Settings. */}
      <div className="h-full min-w-0 flex-1 overflow-y-auto scrollbar-gutter-stable">
        <div key={section} className="mx-auto max-w-[820px] px-12 pt-12 pb-20 animate-rise">
          {body}
        </div>
      </div>
    </div>
  )
}
