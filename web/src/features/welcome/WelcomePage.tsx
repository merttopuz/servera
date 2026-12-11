import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate, useSearch } from '@tanstack/react-router'
import { ArrowLeft, Check, Download, FolderPlus } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Logo } from '@/app/Logo'
import { api } from '@/lib/api'
import { cn } from '@/lib/cn'
import { keys } from '@/lib/queries'
import { BackupTargetSection } from '@/features/settings/BackupTargetSection'
import { CloudflareSection } from '@/features/settings/CloudflareSection'
import { GitHubSection } from '@/features/settings/GitHubSection'
import { NotificationsSection } from '@/features/settings/NotificationsSection'
import { RecoveryKeyCard } from '@/features/settings/RecoveryKeyCard'
import { TwoStepCard } from '../settings/AccountSection'
import { STEP_ITEMS, STEP_TITLES, WELCOME_STEPS, type WelcomeStep } from './steps'

function ProjectStep() {
  return (
    <div className="grid grid-cols-2 gap-3">
      {(
        [
          ['import', <Download key="i" className="size-5" />, 'Import from Railway', 'Every environment, service, variable and domain, with the database data.'],
          ['new', <FolderPlus key="n" className="size-5" />, 'New project', 'Deploy from a Git repository, a Docker image or a database.'],
        ] as const
      ).map(([hash, icon, title, text]) => (
        <Link
          key={hash}
          to="/"
          hash={hash}
          className="flex flex-col gap-3 rounded-[16px] bg-surface-2/50 p-5 shadow-[inset_0_0_0_1px_var(--border)] transition-colors hover:bg-surface-2"
        >
          <span className="flex size-10 items-center justify-center rounded-[12px] bg-surface-3 text-fg">{icon}</span>
          <span>
            <span className="block text-[14.5px] font-semibold">{title}</span>
            <span className="mt-1 block text-[13px] text-fg-muted">{text}</span>
          </span>
        </Link>
      ))}
    </div>
  )
}

/**
 * The steps after creating the owner (experience.md, "First run"): one page each, every one
 * optional and saved on its own, so leaving half-way loses nothing. What is done comes from the
 * server; the same list stays on Projects until it is finished or dismissed.
 */
export function WelcomePage() {
  const navigate = useNavigate()
  const { step: requested } = useSearch({ from: '/welcome' })
  const step: WelcomeStep = requested ?? 'security'
  const index = WELCOME_STEPS.indexOf(step)
  const checklist = useQuery({ queryKey: keys.checklist, queryFn: api.checklist, refetchInterval: 4000 })
  const done = (s: WelcomeStep) => STEP_ITEMS[s].every((id) => checklist.data?.items.find((i) => i.id === id)?.done)
  const go = (s: WelcomeStep) => void navigate({ to: '/welcome', search: { step: s }, replace: true })
  const next = WELCOME_STEPS[index + 1]
  const { title, why } = STEP_TITLES[step]

  return (
    <div className="h-full overflow-y-auto bg-bg">
      <header className="mx-auto flex h-16 max-w-[1040px] items-center gap-3 px-8">
        <Logo withText={false} />
        <span className="text-[15px] font-semibold">Set up Servera</span>
        <Link to="/" className="ml-auto text-[13px] font-medium text-fg-muted hover:text-fg">
          Finish Later
        </Link>
      </header>
      <div className="mx-auto grid max-w-[1040px] grid-cols-[220px_minmax(0,1fr)] gap-12 px-8 pt-6 pb-24">
        <nav aria-label="Setup steps" className="sticky top-6 self-start">
          <ol className="flex flex-col gap-1">
            {WELCOME_STEPS.map((s, i) => {
              const isDone = done(s)
              const current = s === step
              return (
                <li key={s}>
                  <button
                    type="button"
                    onClick={() => go(s)}
                    aria-current={current ? 'step' : undefined}
                    className={cn(
                      'flex w-full items-center gap-3 rounded-[10px] px-2.5 py-2 text-left text-[13.5px] transition-colors',
                      current ? 'bg-surface-2 font-medium text-fg' : 'text-fg-muted hover:bg-surface-2/60 hover:text-fg',
                    )}
                  >
                    <span
                      className={cn(
                        'flex size-6 shrink-0 items-center justify-center rounded-full text-[12px] font-semibold tabular-nums',
                        isDone ? 'bg-success text-bg' : current ? 'bg-fg text-bg' : 'bg-surface-3 text-fg-muted',
                      )}
                    >
                      {isDone ? <Check className="size-3.5" strokeWidth={3} /> : i + 1}
                    </span>
                    {STEP_TITLES[s].label}
                  </button>
                </li>
              )
            })}
          </ol>
          <p className="mt-4 px-2.5 text-[12px] leading-relaxed text-fg-subtle">
            Every step is optional and saved as you go. All of it stays in Settings.
          </p>
        </nav>

        <main key={step} className="min-w-0 animate-rise">
          <p className="text-[12.5px] font-medium text-fg-subtle">
            Step {index + 1} of {WELCOME_STEPS.length}
            {step !== 'project' && ' · Optional'}
          </p>
          <h1 className="mt-1 text-[26px] font-bold tracking-tight">{title}</h1>
          <p className="mt-2 max-w-[600px] text-[14px] text-fg-muted">{why}</p>
          <div className="mt-7 [&>section>div:first-child]:sr-only [&>div>section>div:first-child]:sr-only">
            {step === 'security' && <TwoStepCard />}
            {step === 'backups' && (
              <div className="flex flex-col gap-5">
                <BackupTargetSection />
                <RecoveryKeyCard />
              </div>
            )}
            {step === 'notifications' && <NotificationsSection />}
            {step === 'cloudflare' && <CloudflareSection />}
            {step === 'github' && <GitHubSection />}
            {step === 'project' && <ProjectStep />}
          </div>

          <footer className="mt-10 flex items-center gap-2 border-t border-border pt-5">
            {index > 0 && (
              <Button icon={<ArrowLeft className="size-3.5" />} onClick={() => go(WELCOME_STEPS[index - 1])}>
                Back
              </Button>
            )}
            <span className="flex-1" />
            {next ? (
              done(step) ? (
                <Button variant="primary" onClick={() => go(next)}>
                  Continue
                </Button>
              ) : (
                <Button onClick={() => go(next)}>Skip for Now</Button>
              )
            ) : (
              <Button onClick={() => void navigate({ to: '/' })}>Go to Projects</Button>
            )}
          </footer>
        </main>
      </div>
    </div>
  )
}
