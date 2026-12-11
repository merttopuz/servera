import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import {
  Activity,
  ArrowRight,
  Check,
  Copy,
  Database,
  FileCode2,
  Globe,
  KeyRound,
  Rocket,
  ScrollText,
  ShieldCheck,
  type LucideIcon,
} from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { CopyInline } from '@/components/ui/CopyField'
import { InfoTip } from '@/components/ui/InfoTip'
import { Tooltip } from '@/components/ui/Tooltip'
import { api } from '@/lib/api'
import { cn } from '@/lib/cn'
import { relativeTime } from '@/lib/format'
import { Highlighted, type Lang } from '@/lib/highlight'
import { AgentMark } from './AgentMark'

/** The agents `servera mcp install --agent` configures, and where each keeps its MCP servers. */
const AGENTS: Array<{ id: string; name: string; command: string; where: string }> = [
  { id: 'claude', name: 'Claude Code', command: 'servera mcp install', where: 'Registers it with claude mcp add for your user; --project registers it for this repository.' },
  { id: 'cursor', name: 'Cursor', command: 'servera mcp install --agent cursor', where: 'Writes ~/.cursor/mcp.json; --project writes .cursor/mcp.json.' },
  { id: 'vscode', name: 'VS Code', command: 'servera mcp install --agent vscode --project', where: 'Writes .vscode/mcp.json in this repository.' },
  { id: 'codex', name: 'Codex', command: 'servera mcp install --agent codex', where: 'Writes ~/.codex/config.toml; --project writes .codex/config.toml.' },
  { id: 'gemini', name: 'Gemini CLI', command: 'servera mcp install --agent gemini', where: 'Writes ~/.gemini/settings.json; --project writes .gemini/settings.json.' },
  { id: 'windsurf', name: 'Windsurf', command: 'servera mcp install --agent windsurf', where: 'Writes ~/.codeium/windsurf/mcp_config.json.' },
]
const STDIO = '{ "mcpServers": { "servera": { "command": "servera", "args": ["mcp"] } } }'

const CAPABILITIES: Array<{ icon: LucideIcon; title: string; detail: string }> = [
  { icon: Rocket, title: 'Deploy', detail: 'A directory, a Git repository or a Docker image, with its build and start settings.' },
  { icon: Database, title: 'Databases', detail: 'Postgres, MySQL, MariaDB, Redis and MongoDB, with backups, restores and versions.' },
  { icon: ScrollText, title: 'Logs', detail: 'Build and runtime logs, and why a deploy failed, so it can fix it.' },
  { icon: Globe, title: 'Domains & variables', detail: 'Custom domains, variables with references, TCP proxies.' },
  { icon: Activity, title: 'Operate', detail: 'Metrics, commands in containers, restarts, scaling.' },
  { icon: FileCode2, title: 'Config as code', detail: 'servera.ts in the repository, applied and generated.' },
]

const GUARDRAILS: Array<{ title: string; detail: string }> = [
  { title: 'Your rights, no more', detail: 'An agent acts as the person or token it signs in with, and a token can be limited to projects and a role.' },
  { title: 'Asks before deleting', detail: 'Deleting a project, environment or service needs its name again, and agents ask you before destructive tools.' },
  { title: 'Stops when revoked', detail: 'Revoke its token in Settings and the agent loses access at once.' },
]

/**
 * How to let an AI agent (Claude Code, Cursor, Codex…) deploy and operate projects here: one prompt
 * that has the agent set itself up, the same steps by hand for each agent, a token for agents
 * without a browser, and a note for the repository. Agents act through the servera CLI's MCP
 * server with the rights of whoever signs in. The page wears the AI accent, quietly.
 */
export function AgentsPage() {
  const origin = window.location.origin
  const install = `curl -fsSL ${origin}/cli/install.sh | sh`
  const [agent, setAgent] = useState('claude')
  const prompt = [
    'Set up Servera for this project and deploy it:',
    `1. Install the CLI: \`${install}\``,
    `2. Sign in: \`servera login ${origin}\`. Tell me the code it shows; I approve it in the browser.`,
    '3. Add its MCP server for yourself: `servera mcp install` (or `--agent <yours>`), then reload your tools.',
    '4. With the servera tools: create a project, add the databases this code uses, set its variables, deploy this directory, give it a domain, and tell me the URL.',
    'Ask me before deleting anything.',
  ].join('\n')
  const selected = AGENTS.find((a) => a.id === agent)

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-[1080px] px-10 pb-24">
        <h1 className="sr-only">Agents</h1>

        <section className="ai-aurora flex flex-col items-center pt-16 pb-12 text-center">
          <span className="rise-in inline-flex h-7 items-center gap-2 rounded-full bg-surface/70 px-3 text-[12px] font-medium text-fg-muted shadow-[0_0_0_1px_var(--border)] backdrop-blur">
            <span className="ai-dot size-1.5 rounded-full" />
            MCP server · CLI · API
          </span>
          <h2 className="rise-in mt-5 max-w-[640px] text-[40px] leading-[1.08] font-semibold tracking-[-0.025em] [animation-delay:60ms]">
            Your AI agent, <span className="ai-text">shipping on Servera</span>.
          </h2>
          <p className="rise-in mt-4 max-w-[520px] text-[15px] leading-relaxed text-fg-muted [animation-delay:120ms]">
            It creates services and databases, deploys, reads the logs and fixes what failed, with your rights. Everything it does
            shows here.
          </p>
          <div className="rise-in mt-7 flex items-center gap-2.5 [animation-delay:180ms]" role="list" aria-label="Works with">
            {AGENTS.map((a) => (
              <Tooltip key={a.id} content={a.name}>
                <button
                  type="button"
                  role="listitem"
                  aria-label={`Set up ${a.name}`}
                  onClick={() => {
                    setAgent(a.id)
                    document.getElementById('set-up')?.scrollIntoView({ behavior: 'smooth', block: 'start' })
                  }}
                  className="rounded-[9px] transition-transform duration-200 hover:-translate-y-0.5 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-fg"
                >
                  <AgentMark id={a.id} size={34} />
                </button>
              </Tooltip>
            ))}
          </div>
        </section>

        <section className="rise-in mx-auto max-w-[780px] [animation-delay:240ms]" aria-labelledby="prompt-title">
          <div className="ai-edge overflow-hidden rounded-[18px] bg-surface shadow-[0_0_0_1px_var(--border),0_12px_40px_-12px_rgb(0_0_0/0.18)]">
            <div className="flex h-12 items-center gap-3 border-b border-border pr-2 pl-5">
              <h3 id="prompt-title" className="text-[13.5px] font-semibold">
                Paste into your agent
              </h3>
              <InfoTip label="What happens">
                Your agent installs the CLI, asks you to approve its sign-in on this dashboard, connects itself to Servera and
                deploys this project. You approve each step it asks about.
              </InfoTip>
              <span className="flex-1" />
              <CopyButton text={prompt} />
            </div>
            <pre className="px-5 py-4 font-mono text-[12.5px] leading-[1.75] whitespace-pre-wrap">
              <Highlighted code={prompt} lang="prose" />
            </pre>
          </div>
        </section>

        <ul className="rise-in mt-8 flex flex-wrap items-center justify-center gap-x-6 gap-y-2 [animation-delay:300ms]" aria-label="What it can do">
          {CAPABILITIES.map(({ icon: Icon, title, detail }) => (
            <Tooltip key={title} content={<span className="block max-w-60 leading-relaxed">{detail}</span>}>
              <li
                tabIndex={0}
                className="flex cursor-default items-center gap-2 rounded-[8px] text-[13px] text-fg-muted transition-colors outline-none hover:text-fg focus-visible:text-fg"
              >
                <Icon className="size-4" />
                {title}
              </li>
            </Tooltip>
          ))}
        </ul>

        <div className="mt-14 grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_280px]">
          <section id="set-up" className="scroll-mt-6 self-start rounded-[20px] bg-surface-2/50 p-6 shadow-[inset_0_0_0_1px_var(--border)]">
            <div className="flex items-center gap-1.5">
              <h2 className="text-[15px] font-semibold">Set up by hand</h2>
              <InfoTip>Once per computer. The prompt above does the same steps for you.</InfoTip>
            </div>
            <div className="mt-4 flex flex-wrap gap-1" role="radiogroup" aria-label="Agent">
              {[...AGENTS, { id: 'other', name: '' }].map((a) => {
                const chip = (
                  <button
                    key={a.id}
                    type="button"
                    role="radio"
                    aria-checked={agent === a.id}
                    aria-label={a.name || 'Another agent'}
                    onClick={() => setAgent(a.id)}
                    className={cn(
                      'inline-flex h-8 items-center gap-1.5 rounded-[9px] pl-1.5 text-[12.5px] font-medium whitespace-nowrap transition-[background-color,box-shadow,color] duration-200',
                      a.name ? 'pr-2.5' : 'pr-1.5',
                      agent === a.id
                        ? 'bg-surface text-fg shadow-[0_0_0_1px_var(--border),0_1px_2px_rgb(0_0_0/0.06)]'
                        : 'text-fg-muted hover:bg-surface/60 hover:text-fg',
                    )}
                  >
                    <AgentMark id={a.id} size={20} />
                    {a.name}
                  </button>
                )
                return a.name ? chip : <Tooltip key={a.id} content="Another agent (MCP over stdio)">{chip}</Tooltip>
              })}
            </div>

            <ol className="relative mt-6 flex flex-col gap-6 before:absolute before:top-3 before:bottom-3 before:left-[11px] before:w-px before:bg-border">
              <Step n={1} title="Install the CLI" tip="It matches this installation's version and is checked against the release's checksums.">
                <Snippet code={install} lang="shell" />
              </Step>
              <Step n={2} title="Sign in" tip="Opens this dashboard to approve the code it shows. The token stays on your computer.">
                <Snippet code={`servera login ${origin}`} lang="shell" />
              </Step>
              <Step
                n={3}
                title={selected ? `Connect ${selected.name}` : 'Connect your agent'}
                tip={selected ? selected.where : 'Any agent that starts MCP servers over stdio: add this to its MCP settings.'}
              >
                <div key={agent} className="rise-in [animation-duration:260ms]">
                  {selected ? <Snippet code={selected.command} lang="shell" /> : <Snippet code={STDIO} lang="json" />}
                </div>
              </Step>
            </ol>
          </section>

          <aside className="flex flex-col gap-6">
            <SideList title="Guardrails" icon={<ShieldCheck className="size-4 text-fg-muted" />}>
              {GUARDRAILS.map((g) => (
                <Tooltip key={g.title} content={<span className="block max-w-60 leading-relaxed">{g.detail}</span>} side="left">
                  <li tabIndex={0} className="flex cursor-default items-center gap-3 rounded-[8px] py-1.5 text-[13px] outline-none focus-visible:bg-surface-2">
                    <Check className="size-4 text-success" />
                    {g.title}
                  </li>
                </Tooltip>
              ))}
            </SideList>
            <SignedIn />
          </aside>
        </div>

        <div className="mt-6 grid grid-cols-1 items-start gap-6 lg:grid-cols-2">
          <section className="rounded-[20px] bg-surface-2/50 p-6 shadow-[inset_0_0_0_1px_var(--border)]">
            <div className="flex items-center gap-1.5">
              <KeyRound className="size-4 text-fg-muted" />
              <h2 className="text-[15px] font-semibold">No browser? Use a token</h2>
              <InfoTip>
                For CI jobs, servers and cloud agents. Limit the token to the projects it needs, with the least role that does the job,
                and an expiry. The MCP server and every CLI command read these variables.
              </InfoTip>
            </div>
            <div className="mt-4">
              <Snippet code={`export SERVERA_URL=${origin}\nexport SERVERA_TOKEN=srv_…`} lang="shell" />
            </div>
            <Link
              to="/settings"
              hash="tokens"
              className="mt-3 inline-flex items-center gap-1 text-[12.5px] font-medium text-fg-muted transition-colors hover:text-fg"
            >
              Create a token <ArrowRight className="size-3.5" />
            </Link>
          </section>

          <section className="rounded-[20px] bg-surface-2/50 p-6 shadow-[inset_0_0_0_1px_var(--border)]">
            <div className="flex items-center gap-1.5">
              <FileCode2 className="size-4 text-fg-muted" />
              <h2 className="text-[15px] font-semibold">Tell the next agent</h2>
              <InfoTip>
                An AGENTS.md in the repository tells any agent how the project is deployed. servera.ts describes the services, databases,
                variables and domains: servera config generate writes it from what runs now, servera config apply applies it.
              </InfoTip>
            </div>
            <div className="mt-4">
              <Snippet
                title="AGENTS.md"
                lang="markdown"
                code={[
                  '## Deploying',
                  `This project runs on Servera (${origin}).`,
                  '- `servera up` deploys this directory; `servera logs` shows how it runs.',
                  '- Infrastructure is in servera.ts; change it, then `servera config apply`.',
                  '- Never print or commit secrets; variables hold them.',
                ].join('\n')}
              />
            </div>
          </section>
        </div>
      </div>
    </div>
  )
}

/** The agents and CLIs signed in, by last use. */
function SignedIn() {
  const tokens = useQuery({ queryKey: ['tokens'], queryFn: api.tokens })
  const list = [...(tokens.data ?? [])].sort((a, b) => (b.lastUsedAt ?? '').localeCompare(a.lastUsedAt ?? ''))
  return (
    <SideList title="Signed in">
      {tokens.isPending ? (
        <li className="py-1.5 text-[12.5px] text-fg-muted">Loading…</li>
      ) : list.length === 0 ? (
        <li className="py-1.5 text-[12.5px] text-fg-muted">No agent or CLI yet.</li>
      ) : (
        list.slice(0, 3).map((t) => (
          <li key={t.id} className="flex items-baseline justify-between gap-3 py-1 text-[13px]">
            <span className="min-w-0 truncate">{t.name}</span>
            <span className="shrink-0 text-[12px] text-fg-muted">{t.lastUsedAt ? relativeTime(t.lastUsedAt) : 'unused'}</span>
          </li>
        ))
      )}
      <li className="pt-1.5">
        <Link to="/settings" hash="tokens" className="inline-flex items-center gap-1 text-[12.5px] font-medium text-fg-muted transition-colors hover:text-fg">
          Manage <ArrowRight className="size-3.5" />
        </Link>
      </li>
    </SideList>
  )
}

function SideList({ title, icon, children }: { title: string; icon?: ReactNode; children: ReactNode }) {
  return (
    <section>
      <h2 className="mb-1.5 flex items-center gap-2 px-0.5 text-[12px] font-semibold tracking-[0.02em] text-fg-muted uppercase">
        {icon}
        {title}
      </h2>
      <ul className="flex flex-col">{children}</ul>
    </section>
  )
}

function Step({ n, title, tip, children }: { n: number; title: string; tip?: string; children: ReactNode }) {
  return (
    <li className="relative flex gap-4">
      <span className="z-[1] flex size-6 shrink-0 items-center justify-center rounded-full bg-surface text-[12px] font-semibold text-fg-muted tabular-nums shadow-[0_0_0_1px_var(--border)]">
        {n}
      </span>
      <div className="min-w-0 flex-1">
        <p className="flex h-6 items-center gap-1 text-[13.5px] font-medium">
          {title}
          {tip && <InfoTip>{tip}</InfoTip>}
        </p>
        <div className="mt-2">{children}</div>
      </div>
    </li>
  )
}

/** A command or snippet, highlighted, with its copy button. */
function Snippet({ code, lang, title }: { code: string; lang: Lang; title?: string }) {
  const oneLine = !code.includes('\n') && !title
  return (
    <div className="overflow-hidden rounded-[12px] bg-log-bg shadow-[inset_0_0_0_1px_var(--border)]">
      {title && (
        <div className="flex h-9 items-center border-b border-border pr-1.5 pl-3.5">
          <span className="font-mono text-[12px] text-fg-muted">{title}</span>
          <span className="flex-1" />
          <CopyInline value={code} label={`Copy ${title}`} />
        </div>
      )}
      <div className={cn('flex', oneLine ? 'items-center' : 'items-start')}>
        <pre
          className={cn(
            'min-w-0 flex-1 px-3.5 py-2.5 font-mono text-[12.5px] leading-relaxed',
            lang === 'markdown' || lang === 'prose' ? 'whitespace-pre-wrap' : 'overflow-x-auto',
          )}
        >
          <Highlighted code={code} lang={lang} />
        </pre>
        {!title && (
          <div className={cn('pr-1.5', !oneLine && 'pt-1.5')}>
            <CopyInline value={code} />
          </div>
        )}
      </div>
    </div>
  )
}

/** The prompt's copy button: the page's one primary action. */
function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <button
      type="button"
      onClick={() => {
        void navigator.clipboard.writeText(text).then(() => {
          setCopied(true)
          setTimeout(() => setCopied(false), 1600)
        })
      }}
      className="inline-flex h-8 items-center gap-1.5 rounded-[9px] bg-fg px-3 text-[12.5px] font-semibold text-bg transition-[opacity,transform] duration-150 hover:opacity-90 active:scale-[0.97]"
    >
      {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
      {copied ? 'Copied' : 'Copy prompt'}
    </button>
  )
}
