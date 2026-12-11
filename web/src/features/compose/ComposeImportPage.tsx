import { keepPreviousData, useMutation, useQuery } from '@tanstack/react-query'
import { useNavigate, useSearch } from '@tanstack/react-router'
import { ReactFlowProvider } from '@xyflow/react'
import { ArrowLeft, CircleAlert, FileUp, Info, Link2, Sparkles, Wand2 } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode, type Ref } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { TabsList, TabsRoot, TabsTrigger } from '@/components/ui/Tabs'
import { api, errorMessage } from '@/lib/api'
import { useWorkspace } from '@/lib/workspace'
import { cn } from '@/lib/cn'
import { pluralize } from '@/lib/format'
import { useProject } from '@/lib/queries'
import type { ComposeChoice, ComposePlan, ComposePreview, ComposePublic } from '@/lib/types'
import { ComposeInspector } from './ComposeInspector'
import { ComposePreviewCanvas } from './ComposePreviewCanvas'
import { COMPOSE_HANDOFF } from './composeText'
import { highlightYAML } from './yamlHighlight'

const EXAMPLE = `services:
  wordpress:
    image: wordpress:6
    ports: ["80:80"]
    environment:
      WORDPRESS_DB_HOST: db
      WORDPRESS_DB_USER: wordpress
      WORDPRESS_DB_PASSWORD: \${DB_PASSWORD}
      WORDPRESS_DB_NAME: wordpress
    volumes:
      - wordpress:/var/www/html
    depends_on: [db]

  db:
    image: mariadb:11.4
    environment:
      MARIADB_DATABASE: wordpress
      MARIADB_USER: wordpress
      MARIADB_PASSWORD: \${DB_PASSWORD}
      MARIADB_RANDOM_ROOT_PASSWORD: "1"
    volumes:
      - db:/var/lib/mysql

volumes:
  wordpress:
  db:
`

type Source = 'paste' | 'file' | 'url'

function secret(): string {
  const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'
  const bytes = crypto.getRandomValues(new Uint8Array(32))
  return Array.from(bytes, (b) => alphabet[b % alphabet.length]).join('')
}

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

export function ComposeImportPage() {
  const { current: workspace } = useWorkspace()
  const { project: projectId } = useSearch({ strict: false }) as { project?: string }
  const project = useProject(projectId ?? '')
  const navigate = useNavigate()
  const [source, setSource] = useState<Source>('paste')
  const [content, setContent] = useState(() => {
    const handed = sessionStorage.getItem(COMPOSE_HANDOFF)
    if (handed) sessionStorage.removeItem(COMPOSE_HANDOFF)
    return handed ?? ''
  })
  const [url, setUrl] = useState('')
  const [values, setValues] = useState<Record<string, string>>({})
  const [choices, setChoices] = useState<Record<string, ComposeChoice>>({})
  const [selected, setSelected] = useState<string>()
  const [name, setName] = useState('')

  const request = useDebounced({ content, values, choices }, 450)
  const preview = useQuery({
    queryKey: ['compose-preview', projectId, request],
    queryFn: () => api.composePreview({ ...request, projectId }),
    enabled: request.content.trim().length > 0,
    placeholderData: keepPreviousData,
    retry: false,
    staleTime: Infinity,
  })
  const fetchURL = useMutation({
    mutationFn: () => api.composePreview({ url: url.trim(), values, choices, projectId }),
    onSuccess: (p) => {
      setContent(p.content)
      setSource('paste')
      toast.success('Fetched the file')
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  const plan: ComposePlan | undefined = content.trim() ? preview.data?.plan : undefined
  // A service that left the file (edited away) is no longer selected.
  const selectedService = plan?.services.find((s) => s.name === selected)

  const missing = (plan?.variables ?? []).filter((v) => v.required && !values[v.name]?.trim())
  const defaultName = useMemo(() => {
    const app = plan?.services.find((s) => !s.managed && !s.database) ?? plan?.services[0]
    return app?.name ?? 'compose'
  }, [plan])

  const doImport = useMutation({
    mutationFn: async () => {
      let pid = projectId
      if (!pid) {
        const created = await api.createProject({ name: name.trim() || defaultName, workspaceId: workspace?.id })
        pid = created.project.id
      }
      await api.importCompose(pid, { content, values, choices })
      return pid
    },
    onSuccess: (pid) => {
      toast.success(`Imported ${pluralize(plan?.services.length ?? 0, 'service')}`)
      void navigate({ to: '/projects/$projectId', params: { projectId: pid } })
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  const choose = (service: string, c: ComposeChoice) => setChoices((prev) => ({ ...prev, [service]: { ...prev[service], ...c } }))
  const busy = preview.isFetching || request.content !== content
  const problem = content.trim() && preview.isError ? errorMessage(preview.error) : ''
  const error = problem && problem[0].toUpperCase() + problem.slice(1)
  // The YAML parser names the line it stopped at; the editor marks it.
  const errorLine = Number(/\bline (\d+)\b/.exec(error)?.[1] ?? 0) || undefined
  const editor = useRef<HTMLTextAreaElement>(null)
  const goToLine = (line: number) => {
    const t = editor.current
    if (!t) return
    const start = content.split('\n').slice(0, line - 1).join('\n').length + (line > 1 ? 1 : 0)
    t.focus()
    t.setSelectionRange(start, start)
    t.scrollTop = Math.max(0, (line - 1) * LINE_HEIGHT - t.clientHeight / 3)
  }
  const canImport = !!plan && plan.services.length > 0 && !error && missing.length === 0 && !busy

  return (
    <div className="flex h-full flex-col">
      <header className="flex items-center gap-3 border-b border-border px-5 py-3">
        <Button
          variant="ghost"
          size="sm"
          icon={<ArrowLeft className="size-4" />}
          onClick={() => (projectId ? void navigate({ to: '/projects/$projectId', params: { projectId } }) : void navigate({ to: '/new' }))}
        >
          Back
        </Button>
        <h1 className="text-[15px] font-semibold">Import a Docker Compose file</h1>
        {projectId && project.data && <span className="text-[13px] text-fg-muted">into {project.data.project.name}</span>}
      </header>

      <div className="flex min-h-0 flex-1">
        <aside className="flex w-[440px] shrink-0 flex-col border-r border-border">
          <div className="px-5 pt-4">
            <TabsRoot value={source} onValueChange={(v) => setSource(v as Source)}>
              <TabsList label="Where the file comes from">
                <TabsTrigger value="paste">Paste</TabsTrigger>
                <TabsTrigger value="file">File</TabsTrigger>
                <TabsTrigger value="url">URL</TabsTrigger>
              </TabsList>
            </TabsRoot>
          </div>

          {source === 'url' && (
            <form
              className="flex gap-2 px-5 pb-3"
              onSubmit={(e) => {
                e.preventDefault()
                if (url.trim()) fetchURL.mutate()
              }}
            >
              <Input
                aria-label="URL of the Compose file"
                placeholder="https://github.com/owner/repo/blob/main/compose.yaml"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                className="font-mono text-[12.5px]"
                autoFocus
              />
              <Button type="submit" variant="outline" icon={<Link2 className="size-3.5" />} loading={fetchURL.isPending} disabled={!url.trim()}>
                Fetch
              </Button>
            </form>
          )}
          {source === 'file' && (
            <FileDrop
              onFile={(text) => {
                setContent(text)
                setSource('paste')
              }}
            />
          )}

          <div className="min-h-0 flex-1 px-5 pb-3">
            <CodeArea ref={editor} value={content} onChange={setContent} invalid={!!error} errorLine={errorLine} />
          </div>
          {error && (
            <p role="alert" className="mx-5 mb-3 flex gap-2 rounded-[10px] bg-danger-soft px-3 py-2 text-[12.5px] leading-snug text-danger">
              <CircleAlert className="mt-px size-3.5 shrink-0" aria-hidden />
              <span className="min-w-0 flex-1 break-words">{error}</span>
              {errorLine && (
                <button
                  type="button"
                  onClick={() => goToLine(errorLine)}
                  className="shrink-0 font-medium underline decoration-current/40 underline-offset-2 hover:decoration-current"
                >
                  Go to Line {errorLine}
                </button>
              )}
            </p>
          )}

          {plan && plan.variables.length > 0 && (
            <Variables
              plan={plan}
              values={values}
              onChange={(k, v) => setValues((prev) => ({ ...prev, [k]: v }))}
              onGenerate={(names) => setValues((prev) => ({ ...prev, ...Object.fromEntries(names.map((n) => [n, secret()])) }))}
            />
          )}

          <footer className="space-y-2.5 border-t border-border px-5 py-4">
            {!projectId && plan && plan.services.length > 0 && (
              <Input aria-label="Project name" placeholder={defaultName} value={name} onChange={(e) => setName(e.target.value)} />
            )}
            {missing.length > 0 && (
              <p className="text-[12.5px] text-warning">
                {missing.length === 1 ? `${missing[0].name} needs a value.` : `${missing.length} variables need a value.`}
              </p>
            )}
            <Button variant="primary" className="w-full" loading={doImport.isPending} disabled={!canImport} onClick={() => doImport.mutate()}>
              {plan && plan.services.length > 0 ? `Import ${pluralize(plan.services.length, 'Service')}` : 'Import'}
            </Button>
          </footer>
        </aside>

        <main className="relative min-w-0 flex-1 bg-bg">
          {plan && plan.services.length > 0 && preview.data ? (
            <ReactFlowProvider>
              {/* The open inspector takes the right side: the canvas fits in what is left, so the
                  selected card is never under it. */}
              <div
                className={cn(
                  'absolute inset-y-0 left-0 transition-[opacity,right] duration-200',
                  selectedService ? 'right-[432px]' : 'right-0',
                  busy && 'opacity-80',
                  error && 'opacity-40',
                )}
              >
                <ComposePreviewCanvas preview={preview.data as ComposePreview} selected={selectedService?.name} onSelect={setSelected} />
              </div>
            </ReactFlowProvider>
          ) : (
            <EmptyPreview
              loading={!!content.trim() && preview.isPending}
              onExample={() => {
                setContent(EXAMPLE)
                setSource('paste')
              }}
            />
          )}
          {plan && plan.services.length > 0 && <Summary plan={plan} />}
          {selectedService && (
            <div className="absolute top-4 right-4 bottom-4 flex">
              <ComposeInspector
                // The person's choice shows at once; the plan that follows it arrives a moment later.
                service={{
                  ...selectedService,
                  managed: choices[selectedService.name]?.managed ?? selectedService.managed,
                  public: choices[selectedService.name]?.public ?? selectedService.public,
                }}
                onClose={() => setSelected(undefined)}
                onManaged={(managed) => choose(selectedService.name, { managed, public: managed && selectedService.public === 'domain' ? '' : undefined })}
                onPublic={(pub: ComposePublic) => choose(selectedService.name, { public: pub })}
              />
            </div>
          )}
        </main>
      </div>
    </div>
  )
}

/**
 * A code editor in its simplest form: a textarea whose text is transparent over a coloured copy of
 * it (yamlHighlight); the two scroll together, and the caret and selection are the textarea's own.
 */
// The editor's line height and top padding, in pixels: the error line's mark is placed by them.
const LINE_HEIGHT = 20
const PAD_TOP = 14

function CodeArea({
  ref,
  value,
  onChange,
  invalid,
  errorLine,
}: {
  ref: Ref<HTMLTextAreaElement>
  value: string
  onChange: (v: string) => void
  invalid: boolean
  errorLine?: number
}) {
  const layer = useRef<HTMLPreElement>(null)
  const [scrollTop, setScrollTop] = useState(0)
  const coloured = useMemo(() => highlightYAML(value), [value])
  return (
    <div
      className={cn(
        'flex h-full overflow-hidden rounded-[12px] bg-surface-2/60 font-mono text-[12.5px] leading-[20px] shadow-[inset_0_0_0_1px_var(--border)] focus-within:shadow-[inset_0_0_0_1.5px_var(--accent)]',
        invalid && 'shadow-[inset_0_0_0_1px_color-mix(in_srgb,var(--danger)_50%,transparent)]',
      )}
    >
      <div className="relative min-w-0 flex-1 overflow-hidden">
        {errorLine && (
          <div
            aria-hidden
            className="pointer-events-none absolute inset-x-0 bg-[color-mix(in_srgb,var(--danger)_14%,transparent)] shadow-[inset_2px_0_0_var(--danger)]"
            style={{ top: PAD_TOP + (errorLine - 1) * LINE_HEIGHT - scrollTop, height: LINE_HEIGHT }}
          />
        )}
        <pre
          ref={layer}
          aria-hidden
          className="pointer-events-none absolute inset-0 m-0 overflow-hidden px-4 py-3.5 font-[inherit] whitespace-pre text-fg"
        >
          {coloured}
          {/* a last empty line keeps the layer as tall as the textarea's content */}
          {' '}
        </pre>
        <textarea
          ref={ref}
          aria-label="Compose file"
          spellCheck={false}
          autoCapitalize="off"
          autoComplete="off"
          wrap="off"
          placeholder={'services:\n  web:\n    image: nginx\n    ports: ["80:80"]'}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          onScroll={(e) => {
            const t = e.currentTarget
            setScrollTop(t.scrollTop)
            if (layer.current) {
              layer.current.scrollTop = t.scrollTop
              layer.current.scrollLeft = t.scrollLeft
            }
          }}
          onKeyDown={(e) => {
            if (e.key !== 'Tab') return
            e.preventDefault()
            const t = e.currentTarget
            const { selectionStart: a, selectionEnd: b } = t
            onChange(value.slice(0, a) + '  ' + value.slice(b))
            requestAnimationFrame(() => t.setSelectionRange(a + 2, a + 2))
          }}
          className="absolute inset-0 h-full w-full resize-none bg-transparent px-4 py-3.5 text-transparent caret-[var(--fg)] outline-none selection:bg-[color-mix(in_srgb,var(--accent)_28%,transparent)] placeholder:text-fg-subtle"
        />
      </div>
    </div>
  )
}

function FileDrop({ onFile }: { onFile: (text: string) => void }) {
  const input = useRef<HTMLInputElement>(null)
  const [over, setOver] = useState(false)
  const read = (f: File | undefined) => {
    if (!f) return
    if (f.size > 256 * 1024) {
      toast.error('The file is larger than 256 KiB')
      return
    }
    void f.text().then(onFile)
  }
  return (
    <div className="px-5 pb-3">
      <button
        type="button"
        onClick={() => input.current?.click()}
        onDragOver={(e) => {
          e.preventDefault()
          setOver(true)
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault()
          setOver(false)
          read(e.dataTransfer.files[0])
        }}
        className={cn(
          'flex w-full flex-col items-center gap-1.5 rounded-[12px] px-4 py-6 text-center text-[13px] text-fg-muted transition-colors',
          'shadow-[inset_0_0_0_1px_var(--border-strong)] [border-style:dashed] hover:bg-surface-2/60',
          over && 'bg-[color-mix(in_srgb,var(--accent)_8%,transparent)] text-fg shadow-[inset_0_0_0_1.5px_var(--accent)]',
        )}
      >
        <FileUp className="size-5" aria-hidden />
        <span>
          Drop <span className="font-mono text-[12px]">docker-compose.yml</span> here, or choose it
        </span>
      </button>
      <input ref={input} type="file" accept=".yml,.yaml,application/yaml,text/yaml" className="hidden" onChange={(e) => read(e.target.files?.[0])} />
    </div>
  )
}

function Variables({
  plan,
  values,
  onChange,
  onGenerate,
}: {
  plan: ComposePlan
  values: Record<string, string>
  onChange: (name: string, value: string) => void
  onGenerate: (names: string[]) => void
}) {
  const empty = plan.variables.filter((v) => v.secret && !values[v.name])
  return (
    <section className="max-h-[38%] shrink-0 overflow-y-auto border-t border-border px-5 py-3.5" aria-label="Variables">
      <div className="mb-2 flex items-center justify-between">
        <h2 className="text-[11.5px] font-semibold tracking-wide text-fg-subtle uppercase">Variables · {plan.variables.length}</h2>
        {empty.length > 0 && (
          <Button variant="ghost" size="xs" icon={<Wand2 className="size-3" />} onClick={() => onGenerate(empty.map((v) => v.name))}>
            Generate {empty.length === 1 ? 'Secret' : 'Secrets'}
          </Button>
        )}
      </div>
      <ul className="space-y-2">
        {plan.variables.map((v) => (
          <li key={v.name}>
            <label className="mb-1 flex items-baseline gap-2 text-[12px]">
              <span className="font-mono font-medium">{v.name}</span>
              {v.required && !values[v.name] && <span className="size-1.5 rounded-full bg-warning" aria-label="needs a value" />}
              <span className="ml-auto truncate text-fg-subtle">{v.usedBy.join(', ')}</span>
            </label>
            <div className="flex gap-1.5">
              <Input
                aria-label={v.name}
                value={values[v.name] ?? ''}
                placeholder={v.default ? `${v.default} (default)` : v.required ? 'needs a value' : ''}
                onChange={(e) => onChange(v.name, e.target.value)}
                className="h-8 font-mono text-[12.5px]"
              />
              {v.secret && (
                <Button variant="outline" size="sm" className="h-8" aria-label={`Generate ${v.name}`} title="Generate a random secret" onClick={() => onGenerate([v.name])}>
                  <Wand2 className="size-3.5" />
                </Button>
              )}
            </div>
          </li>
        ))}
      </ul>
    </section>
  )
}

/** What the import makes, in one line, and what it leaves out. */
function Summary({ plan }: { plan: ComposePlan }) {
  const dbs = plan.services.filter((s) => s.managed).length
  const domains = plan.services.filter((s) => s.public === 'domain').length
  const builds = plan.services.filter((s) => s.build).length
  const notes = plan.services.reduce((n, s) => n + (s.notCarried?.length ?? 0), 0)
  const parts = [
    pluralize(plan.services.length, 'service'),
    dbs ? pluralize(dbs, 'managed database') : '',
    domains ? pluralize(domains, 'domain') : '',
    builds ? `${builds} to connect to a repository` : '',
  ].filter(Boolean)
  const extra: ReactNode[] = [
    ...(plan.skipped ?? []).map((s) => `${s.name} is left out: ${s.reason}.`),
    ...(plan.notes ?? []),
  ]
  return (
    <div className="pointer-events-none absolute top-4 left-4 flex max-w-[min(560px,calc(100%-440px))] flex-col gap-2">
      <div className="pointer-events-auto flex w-fit items-center gap-2 rounded-full bg-material px-3.5 py-1.5 text-[12.5px] shadow-[0_0_0_1px_var(--border-strong),0_8px_24px_-12px_rgb(0_0_0/0.4)] backdrop-blur-xl">
        <Sparkles className="size-3.5 text-fg-muted" aria-hidden />
        {parts.join(' · ')}
        {notes > 0 && <span className="text-warning">· {pluralize(notes, 'setting')} not carried over</span>}
      </div>
      {extra.map((e, i) => (
        <p
          key={i}
          className="pointer-events-auto flex w-fit gap-2 rounded-[10px] bg-material px-3 py-1.5 text-[12px] text-fg-muted shadow-[0_0_0_1px_var(--border)] backdrop-blur-xl"
        >
          <Info className="mt-px size-3.5 shrink-0" aria-hidden />
          {e}
        </p>
      ))}
    </div>
  )
}

function EmptyPreview({ loading, onExample }: { loading: boolean; onExample: () => void }) {
  return (
    <div className="flex h-full items-center justify-center p-8">
      <div className="max-w-sm text-center animate-rise">
        <h2 className="text-[20px] font-semibold">{loading ? 'Reading the file…' : 'Your services appear here'}</h2>
        <p className="mt-2 text-[14px] leading-relaxed text-fg-muted">
          Paste a Compose file, drop one, or give its URL. Each service becomes a Servera service, and its databases become managed ones,
          with backups. Nothing is created until you import.
        </p>
        {!loading && (
          <Button variant="outline" className="mt-5" onClick={onExample}>
            Try an Example
          </Button>
        )}
      </div>
    </div>
  )
}
