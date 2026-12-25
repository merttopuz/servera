// A folder from this computer as one file for POST /plans: read in the browser, without what is
// installed or built again on the server and without secrets, and packed as a .tar.gz. The rules are
// the server's (internal/plan), which applies them once more; vectors.json there holds both to them.
import { PackError, type Entry } from './dropped'
import { bytes as size, count } from './format'
import rules from './leave.json'

/** Why something stayed on the computer (the server's words, internal/plan/leave.go). */
export type Why = 'secret' | 'installed' | 'built' | 'history' | 'ignored' | 'link' | 'name' | 'junk'

export interface Packed {
  /** What the folder is called; empty when things were dropped without one. */
  name: string
  body: Blob
  files: number
  /** What stayed here, folders with a slash at the end. */
  left: Array<{ path: string; why: Why }>
  /** The values of its .env files by folder ('' is the folder itself): they stay here until Deploy. */
  env: Record<string, Record<string, string>>
}

export type Progress = { step: 'read'; files: number } | { step: 'pack'; done: number; total: number }

/** What the server takes (internal/archive). */
export const MOST = { files: 100_000, bytes: 2 * 1024 ** 3, depth: 32 }

// ---- what stays --------------------------------------------------------------------------------

const glob = (pattern: string) => new RegExp(`^${pattern.replace(/[.+^${}()|\\]/g, '\\$&').replace(/\*/g, '[^/]*').replace(/\?/g, '[^/]')}$`, 'i')
/** Whether a file fits one of the patterns; one with a slash names its folder too. */
const globs = (patterns: string[]) => {
  const all = patterns.map((p) => ({ re: glob(p), parts: p.split('/').length }))
  return (path: string) => all.some(({ re, parts }) => re.test(path.split('/').slice(-parts).join('/')))
}
const base = (path: string) => path.slice(path.lastIndexOf('/') + 1)

const folders = rules.folders as Record<string, Why>
const beside = Object.entries(rules.beside).map(([folder, r]) => ({ folder, why: r.why as Why, has: globs(r.files) }))
const holds = rules.holds as Record<string, Why>
const junk = globs(rules.junk)
const open = globs(rules.open)
const secret = globs(rules.secret)
const mayHoldKey = globs(rules.private.files)
const keyStart = new RegExp(rules.private.start)
const keyMarks = rules.private.marks.map((m) => new RegExp(m))

/** Why a folder never travels, by its name; undefined when it may. */
export function folderLeft(path: string): Why | undefined {
  const parts = path.split('/')
  return folders[parts[parts.length - 1]] ?? (parts.length > 1 ? folders[parts.slice(-2).join('/')] : undefined)
}

/** Why a folder stays next to these files: `target` beside a Cargo.toml. */
export function besideLeft(path: string, files: string[]): Why | undefined {
  return beside.find((r) => r.folder === base(path) && files.some((f) => r.has(base(f))))?.why
}

/** Why a file stays, by its name. ".env " and ".env." are .env on some computers. */
export function fileLeft(path: string): Why | undefined {
  const name = path.replace(/[. ]+$/, '')
  if (junk(name)) return 'junk'
  return !open(name) && secret(name) ? 'secret' : undefined
}

/** Whether a file is a private key, by how it begins, whatever it is called. */
export const startsAsKey = (text: string) => keyStart.test(text)

/** Whether what is in such a file is a private key or an access token. */
export const holdsKey = (text: string) => keyMarks.some((re) => re.test(text))

const isEnv = (path: string) => /^\.env(?:$|\.)/i.test(base(path)) && !open(base(path))

/** Git on these takes upper and lower case for the same, so it never showed such a file to whoever counts on it staying. */
const anyCase = /^(?:Mac|Win)/.test(globalThis.navigator?.platform ?? '')

/**
 * The .gitignore files of a folder (and .serveraignore, which is written the same), read as git reads them. In
 * `anyCase` a line keeps a file back in either; the server tells them apart, so "!" takes back only what is written the same.
 */
export class Ignore {
  private rules: Array<{ base: string; re: RegExp; loose?: RegExp; back: boolean; dirOnly: boolean }> = []
  private readonly anyCase: boolean

  constructor(anyCase = false) {
    this.anyCase = anyCase
  }

  /** Adds one file; `at` is its folder. The outer ones come first. */
  add(at: string, content: string) {
    for (const raw of content.replace(/^\uFEFF/, '').split('\n')) {
      let line = raw.replace(/\r$/, '')
      while (line.endsWith(' ') && !line.endsWith('\\ ')) line = line.slice(0, -1)
      if (!line || line.startsWith('#')) continue
      const back = line.startsWith('!')
      if (back || line.startsWith('\\#') || line.startsWith('\\!')) line = line.slice(1)
      const dirOnly = line.endsWith('/')
      if (dirOnly) line = line.replace(/\/+$/, '')
      const re = line && pattern(line)
      // Both are asked: "[!a]" fits "A" only where case counts.
      if (re) this.rules.push({ base: at, re, loose: this.anyCase && !back ? new RegExp(re, 'i') : undefined, back, dirOnly })
    }
  }

  /** Whether the path itself is ignored; what lies above it is the caller's to ask first. */
  has(path: string, dir: boolean): boolean {
    for (let i = this.rules.length - 1; i >= 0; i--) {
      const r = this.rules[i]
      if (r.base && !path.startsWith(r.base + '/')) continue
      const own = r.base ? path.slice(r.base.length + 1) : path
      if ((!r.dirOnly || dir) && (r.re.test(own) || r.loose?.test(own))) return !r.back
    }
    return false
  }
}

function pattern(line: string): RegExp | undefined {
  let out = line.includes('/') ? '^' : '^(?:.*/)?'
  line = line.replace(/^\//, '')
  for (let i = 0; i < line.length; i++) {
    const c = line[i]
    if (c === '*' && line[i + 1] !== '*') out += '[^/]*'
    else if (c === '*') {
      const before = i === 0 || line[i - 1] === '/'
      i++
      if (before && line[i + 1] === '/') {
        out += '(?:.*/)?'
        i++
      } else out += before && i + 1 === line.length ? '.+' : '[^/]*'
    } else if (c === '?') out += '[^/]'
    else if (c === '[' && line.indexOf(']', i + 2) > 0) {
      const end = line.indexOf(']', i + 2)
      out += `[${line.slice(i + 1, end).replace(/^!/, '^').replace(/[\\[]/g, '\\$&')}]`
      i = end
    } else {
      if (c === '\\' && i + 1 < line.length) i++
      out += line[i].replace(/[.*+?^${}()|[\]\\/]/, '\\$&')
    }
  }
  try {
    return new RegExp(out + '$')
  } catch {
    return undefined // a class git would not read either
  }
}

// ---- .env --------------------------------------------------------------------------------------

/** The variables of a .env file. A quoted value may go on over several lines. */
export function readEnv(content: string): Array<[name: string, value: string]> {
  const out: Array<[string, string]> = []
  const lines = content.replace(/^\uFEFF/, '').replace(/\r\n/g, '\n').split('\n')
  for (let i = 0; i < lines.length; i++) {
    const m = /^(?:export\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s*(?:=|:\s)\s*(.*)$/.exec(lines[i].trim())
    if (!m) continue
    let text = m[2]
    if (/^["'`]/.test(text) && !closes(text.slice(1), text[0])) {
      const more = lines.slice(i + 1).findIndex((l) => closes(l, text[0]))
      if (more >= 0) {
        text = [text, ...lines.slice(i + 1, i + 2 + more)].join('\n')
        i += more + 1
      }
    }
    out.push([m[1], valueOf(text.trim())])
  }
  return out
}

const closes = (text: string, quote: string) => (quote === '"' ? /^(?:[^"\\]|\\[^])*"/.test(text) : text.includes(quote))

function valueOf(text: string): string {
  const quoted = /^(?:"((?:[^"\\]|\\[^])*)"|'([^']*)'|`([^`]*)`)\s*(?:#.*)?$/.exec(text)
  if (quoted) {
    const [, double, single, back] = quoted
    if (double === undefined) return (single ?? back).trim()
    return double.replace(/\\([^])/g, (_, c: string) => ({ n: '\n', r: '\r', t: '\t' })[c] ?? (/["\\$`]/.test(c) ? c : `\\${c}`)).trim()
  }
  if (text.startsWith('#')) return ''
  const note = text.indexOf(' #')
  return (note < 0 ? text : text.slice(0, note)).trim()
}

const WHICH = /^(?:[A-Z0-9]+_)*(?:DB|DATABASE)_(?:CONNECTION|DRIVER|TYPE|ENGINE|CLIENT|DIALECT|PROVIDER|ADAPTER|VENDOR)$/
const ENGINE = /^(?:postgres.*|pg|pgsql|.*\.postgresql.*|cockroachdb|mysql.*|.*\.mysql|mariadb.*|mongo.*|sqlite.*|better-sqlite3?|.*\.sqlite3|turso|libsql|redis|valkey)$/i
const HERE = /^(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[?::1\]?|host\.docker\.internal)(?::\d+)?$/i
const PLAIN = /^(?:true|false|yes|no|on|off|[01]|development|production|staging|test|local|debug|info|warn(?:ing)?|error)$/i
const HIDES = /passw|passphrase|secret|token|credential|private|dsn|(?:^|_)pass$|(?:^|_)pwd$|(?:^|_)keys?$|api_?key/i
const PUBLIC = /(?:public|publishable|site)_?key|key_?id$|anon_key/i
const PAGE = /^https?:\/\/(?:localhost|127\.0\.0\.1|0\.0\.0\.0)(?::\d+)?(?:\/[\w./-]*)?$/i
const PORT = /(?:^|_)PORT$/
const FILE = /^file:|^sqlite|\.(?:db|sqlite3?)$|^:memory:$/i
const SCHEME = /^[a-z][a-z0-9+.-]*:\/\//i
const NEAR = /^[a-z][a-z0-9+.-]*:\/\/(?:[^/@\s]*@)?(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]|host\.docker\.internal|[a-z0-9_-]+|10\.[\d.]+|192\.168\.[\d.]+)(?::\d+)?(?:[/?#]\S*)?$/i

const WORD = /^[A-Za-z0-9_.+-]+$/
// eslint-disable-next-line no-control-regex
const NO_PATH = /[;=\u0000-\u001f\u007f]/

/** The path of a database file, without what is written behind it: a token may be. A list of settings is none. */
const fileOf = (value: string) => {
  const path = value.replace(/\?[^]*$/, '')
  return FILE.test(path) && !NO_PATH.test(path) && !/:\/\/|@/.test(path.replace(/^(?:sqlite[a-z0-9+.-]*|file):\/\//i, '')) ? path : ''
}

/**
 * All that leaves this computer of a .env before Deploy: the names in it, and of the values only what
 * cannot be a secret and decides the plan: a switch, a port, an address of this computer, the path of
 * a database file, what kind of database an address is for (plan.NamesOnly).
 */
export function namesOnly(content: string): string {
  const told = (name: string, value: string) => {
    if (!value || (WHICH.test(name) && WORD.test(value) && ENGINE.test(value)) || HERE.test(value)) return value
    if ((PLAIN.test(value) && (!HIDES.test(name) || PUBLIC.test(name))) || PAGE.test(value) || (PORT.test(name) && /^\d{2,5}$/.test(value))) return value
    if (fileOf(value)) return fileOf(value)
    const scheme = SCHEME.exec(value)?.[0]
    if (scheme && !/^http/i.test(scheme)) return scheme + (NEAR.test(value) ? 'localhost' : '')
    return '[kept]'
  }
  return readEnv(content).map(([name, value]) => `${name}=${told(name, value)}\n`).join('')
}

// ---- reading -----------------------------------------------------------------------------------

interface Found {
  path: string
  body: Blob
}

const changed = (path: string) => new PackError(`${path} changed while it was read. Drop the folder again.`)
const text = (b: Blob, path: string) =>
  b.text().catch(() => {
    throw changed(path)
  })
const SMALL = 1 << 20

/** Goes through a folder and keeps what an app is made of. */
async function read(root: Entry, tell: (files: number) => void, stop?: AbortSignal) {
  const files: Found[] = []
  const left: Packed['left'] = []
  const env: Packed['env'] = {}
  const ignore = new Ignore(anyCase)
  const parts = new Map<string, { files: number; bytes: number }>() // the folders right inside it
  let bytes = 0

  /** Counts a file, and gives up when there is more than an app is made of. */
  const weigh = (path: string, more: number) => {
    bytes += more
    const part = path.includes('/') ? path.slice(0, path.indexOf('/')) : ''
    const w = parts.get(part) ?? { files: 0, bytes: 0 }
    parts.set(part, { files: w.files + 1, bytes: w.bytes + more })
    const by = bytes > MOST.bytes ? 'bytes' : files.length > MOST.files ? 'files' : undefined
    if (!by) return
    const [heaviest] = [...parts].sort((a, b) => b[1][by] - a[1][by])
    throw new PackError(
      `This folder holds more than ${by === 'bytes' ? size(MOST.bytes) : `${count(MOST.files)} files`}${heaviest[0] ? `, most of it in ${heaviest[0]}` : ''}. Drop the folder of the app itself, or name what it does not need in a .gitignore.`,
    )
  }

  const walk = async (dir: Entry, at: string, depth: number): Promise<void> => {
    stop?.throwIfAborted()
    if (depth > MOST.depth) throw new PackError(`There are folders within folders more than ${MOST.depth} deep in ${at.split('/')[0]}.`)
    const inside = (await dir.list!()).map((e) => ({ ...e, name: e.name.normalize('NFC') })).sort((a, b) => (a.name < b.name ? -1 : 1))
    const names = inside.filter((e) => e.file).map((e) => e.name)
    const held = names.map((n) => holds[n]).find(Boolean)
    if (held && at) return void left.push({ path: `${at}/`, why: held })
    for (const name of ['.gitignore', '.serveraignore']) {
      const own = inside.find((e) => e.name === name && e.file)
      if (own) ignore.add(at, await (await own.file!()).text())
    }

    for (const e of inside) {
      const path = at ? `${at}/${e.name}` : e.name
      if (e.list) {
        const why = folderLeft(path) ?? besideLeft(path, names) ?? (ignore.has(path, true) ? 'ignored' : undefined)
        if (why) left.push({ path: `${path}/`, why })
        else await walk(e, path, depth + 1)
        continue
      }
      let why = fileLeft(path)
      const body = why === 'junk' ? undefined : await e.file!()
      if (body && isEnv(path) && body.size <= SMALL) {
        // Its names go with the folder, so that the plan knows them; its values stay.
        const content = await text(body, path)
        for (const [name, value] of readEnv(content)) keep(env, at, base(path), name, value)
        files.push({ path, body: new Blob([namesOnly(content)]) })
      } else if (body && base(path) === 'master.key') {
        keep(env, at.replace(/(?:^|\/)config$/, ''), '.env', 'RAILS_MASTER_KEY', (await text(body, path)).trim())
      }
      why ??= ignore.has(path, false) ? 'ignored' : body && body.size <= SMALL && (startsAsKey(await text(body.slice(0, 256), path)) || (mayHoldKey(path) && holdsKey(await text(body, path)))) ? 'secret' : undefined
      if (why || !body) {
        if (why && why !== 'junk') left.push({ path, why })
        continue
      }
      files.push({ path, body })
      weigh(path, body.size)
      if (files.length % 50 === 0) tell(files.length)
    }
  }
  await walk(root, '', 0)
  return { files, left, env, bytes }
}

/** What a later one of .env, .env.production, .env.local and .env.production.local says goes before. */
const RANK = ['.env', '.env.production', '.env.local', '.env.production.local']

function keep(env: Packed['env'], at: string, file: string, name: string, value: string) {
  const rank = RANK.indexOf(file.toLowerCase())
  if (rank < 0 || !value) return // .env.test, .env.development: not for a server
  const known = (env[at] ??= {})
  const key = `${name}\n` // where the value came from, until all are read
  if (Number(known[key] ?? -1) > rank) return
  known[key] = String(rank)
  known[name] = value
}

// ---- packing -----------------------------------------------------------------------------------

const encoder = new TextEncoder()

/** One header of a tar file; a name that does not fit in it goes before it in a header of its own. */
export function tarHeader(path: string, size: number, modified: number, type = '0'): Uint8Array<ArrayBuffer>[] {
  const name = encoder.encode(path)
  const out: Uint8Array<ArrayBuffer>[] = []
  if (type === '0' && (name.length > 100 || name.length !== path.length)) {
    const record = ` path=${path}\n`
    const length = encoder.encode(record).length
    let digits = String(length).length
    while (String(length + digits).length !== digits) digits++
    const body = encoder.encode(`${length + digits}${record}`)
    out.push(...tarHeader('PaxHeader', body.length, modified, 'x'), body, padding(body.length))
  }
  const h = new Uint8Array(512)
  const put = (at: number, s: string | Uint8Array) => h.set(typeof s === 'string' ? encoder.encode(s) : s, at)
  const octal = (n: number, width: number) => n.toString(8).padStart(width - 1, '0') + '\0'
  put(0, name.subarray(0, 100))
  put(100, '0000644\0' + '0000000\0' + '0000000\0' + octal(size, 12) + octal(Math.max(0, Math.floor(modified / 1000)), 12) + ' '.repeat(8) + type)
  put(257, 'ustar\0' + '00')
  put(148, octal(h.reduce((a, b) => a + b, 0), 7) + ' ')
  out.push(h)
  return out
}

const padding = (size: number) => new Uint8Array((512 - (size % 512)) % 512)

const PIECE = 4 << 20

async function* tar(files: Found[], tell: (done: number) => void, stop?: AbortSignal): AsyncGenerator<Uint8Array<ArrayBuffer>> {
  let done = 0
  for (const { path, body } of files) {
    yield* tarHeader(path, body.size, body instanceof File ? body.lastModified : Date.now())
    for (let at = 0; at < body.size; at += PIECE) {
      stop?.throwIfAborted()
      let piece: ArrayBuffer
      try {
        piece = await body.slice(at, at + PIECE).arrayBuffer()
      } catch {
        throw changed(path)
      }
      yield new Uint8Array(piece)
      tell((done += piece.byteLength))
    }
    yield padding(body.size)
  }
  yield new Uint8Array(1024)
}

async function gzip(pieces: AsyncIterable<Uint8Array<ArrayBuffer>>): Promise<Blob> {
  const zip = new CompressionStream('gzip')
  const all: Blob[] = []
  const collect = (async () => {
    // Many small arrays become one blob now and then: a browser keeps those outside the page's memory.
    let some: Uint8Array<ArrayBuffer>[] = []
    let size = 0
    const reader = (zip.readable as ReadableStream<Uint8Array<ArrayBuffer>>).getReader()
    for (;;) {
      const { done, value } = await reader.read()
      if (value) size += some.push(value) && value.length
      if (done || size > 16 << 20) {
        all.push(new Blob(some))
        some = []
        size = 0
      }
      if (done) return
    }
  })()
  const writer = zip.writable.getWriter()
  try {
    for await (const piece of pieces) if (piece.length) await writer.write(piece)
    await writer.close()
  } catch (err) {
    void writer.abort(err).catch(() => {})
    await collect.catch(() => {})
    throw err
  }
  await collect
  return new Blob(all, { type: 'application/gzip' })
}

const PICTURES = /\.(?:jpe?g|png|gif|heic|heif|webp|raw|cr2|nef|arw|dng|tiff?|psd|mov|mp4|m4v|avi|mkv|mp3|m4a|wav|flac|aac)$/i

/** Reads a folder and packs what an app is made of. */
export async function pack(root: Entry, { onProgress, signal }: { onProgress?: (p: Progress) => void; signal?: AbortSignal } = {}): Promise<Packed> {
  if (typeof CompressionStream === 'undefined') throw new PackError('This browser cannot pack a folder. Drop it as a .zip.')
  const { files, left, env, bytes } = await read(root, (n) => onProgress?.({ step: 'read', files: n }), signal)
  // Nothing in an album can run, and a gigabyte of it need not travel to be told so.
  if (files.length > 0 && bytes > 20 << 20 && files.every((f) => PICTURES.test(f.path))) {
    throw new PackError('There are only pictures in this folder, and nothing that shows them. Add an index.html.')
  }
  let told = 0
  const body = await gzip(
    tar(
      files,
      (done) => {
        if (done - told < bytes / 200) return
        told = done
        onProgress?.({ step: 'pack', done, total: bytes })
      },
      signal,
    ),
  )
  for (const known of Object.values(env)) for (const key of Object.keys(known)) if (key.endsWith('\n')) delete known[key]
  return { name: root.name, body, files: files.length, left, env }
}
