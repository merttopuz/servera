/**
 * Variable references (${{KEY}}, ${{shared.KEY}}, ${{Service.KEY}}): the candidates a value can
 * use, the reference being typed at the caret, and a fuzzy match that ranks them the way people
 * type ("pgs" finds Postgres, "pgurl" Postgres.DATABASE_URL). Pure functions, no React.
 */

/** The server's syntax (internal/server/vars.go refRe). */
export const REF_PATTERN = /\$\{\{\s*(?:([^{}]+?)\.)?([A-Za-z_][A-Za-z0-9_]*)\s*\}\}/g

export type CandidateKind = 'own' | 'provided' | 'shared' | 'service'

export interface Candidate {
  /** What goes between ${{ and }}: KEY, shared.KEY or Service.KEY. */
  path: string
  kind: CandidateKind
  key: string
  /** The service a 'service' candidate belongs to. */
  serviceId?: string
}

export interface ReferenceScope {
  id: string
  name: string
  slug: string
  kind: string
  template: string
  icon: string
  sourceType: string
  own: string[]
  provided: string[]
}

export interface References {
  shared: string[]
  services: ReferenceScope[]
}

/**
 * The references a value can use: for a service's own value, its variables as ${{KEY}}; the shared
 * ones; and every other service's, by name (as Railway writes them) unless the name cannot be
 * written in a reference or is not unique, then by slug.
 */
export function referenceCandidates(refs: References, selfId?: string): Candidate[] {
  const out: Candidate[] = []
  const self = refs.services.find((s) => s.id === selfId)
  if (self) {
    for (const key of self.own) out.push({ path: key, kind: 'own', key })
    for (const key of self.provided) out.push({ path: key, kind: 'provided', key })
  }
  for (const key of refs.shared) out.push({ path: `shared.${key}`, kind: 'shared', key })
  const names = new Map<string, number>()
  for (const s of refs.services) names.set(s.name.toLowerCase(), (names.get(s.name.toLowerCase()) ?? 0) + 1)
  for (const s of refs.services) {
    if (s.id === selfId) continue
    const scope = /^[^{}.]+$/.test(s.name) && names.get(s.name.toLowerCase()) === 1 && s.name.toLowerCase() !== 'shared' ? s.name : s.slug
    for (const key of [...s.own, ...s.provided]) out.push({ path: `${scope}.${key}`, kind: 'service', key, serviceId: s.id })
  }
  return out
}

/**
 * The reference being typed at the caret: from its "$" to the caret, with what was typed after
 * "${{" as the query. null when the caret is not in one.
 */
export function referenceAtCaret(text: string, caret: number): { start: number; query: string } | null {
  const before = text.slice(0, caret)
  const dollar = before.lastIndexOf('$')
  if (dollar < 0) return null
  const typed = before.slice(dollar)
  const m = /^\$(?:\{(?:\{\s*([^{}\s]*))?)?$/.exec(typed)
  if (!m) return null
  return { start: dollar, query: m[1] ?? '' }
}

/** Inserts ${{path}} for the reference typed from start to caret; returns the text and the new caret. */
export function insertReference(text: string, start: number, caret: number, path: string): { text: string; caret: number } {
  // A "}}" already right after the caret (typed before) is the reference's own.
  const after = text.slice(caret).replace(/^\s*\}\}/, '')
  const ref = `\${{${path}}}`
  return { text: text.slice(0, start) + ref + after, caret: start + ref.length }
}

export interface Match {
  candidate: Candidate
  score: number
  /** Indices in candidate.path the query matched, for underlining. */
  hits: number[]
}

const boundary = (s: string, i: number) => i === 0 || s[i - 1] === '.' || s[i - 1] === '_' || (/[a-z]/.test(s[i - 1]) && /[A-Z]/.test(s[i]))

/**
 * A fuzzy match of query against path: every query character in order, case-insensitive. Matches
 * at the start of a word (after ".", "_" or a case change) and runs of consecutive characters score
 * higher, so "pgs" ranks Postgres.* first and "dburl" finds DATABASE_URL. null when it does not match.
 */
export function fuzzyMatch(query: string, path: string): { score: number; hits: number[] } | null {
  if (!query) return { score: 0, hits: [] }
  const q = query.toLowerCase()
  const p = path.toLowerCase()
  // Best of a greedy pass from every place the first character occurs.
  let best: { score: number; hits: number[] } | null = null
  for (let from = p.indexOf(q[0]); from >= 0; from = p.indexOf(q[0], from + 1)) {
    const hits: number[] = []
    let i = from
    for (const ch of q) {
      // Prefer the next word start that matches, else the next character.
      let at = -1
      for (let j = i; j < p.length; j++) {
        if (p[j] === ch && (boundary(path, j) || hits.length > 0 && j === hits[hits.length - 1] + 1)) {
          at = j
          break
        }
      }
      if (at < 0) at = p.indexOf(ch, i)
      if (at < 0) {
        hits.length = 0
        break
      }
      hits.push(at)
      i = at + 1
    }
    if (hits.length !== q.length) continue
    let score = 0
    hits.forEach((h, n) => {
      score += 1
      if (boundary(path, h)) score += 8
      if (n > 0 && h === hits[n - 1] + 1) score += 5
    })
    score -= hits[0] * 0.5 // earlier is better
    score -= (path.length - q.length) * 0.05 // shorter is better
    if (p.startsWith(q)) score += 20
    if (!best || score > best.score) best = { score, hits }
  }
  return best
}

const kindOrder: Record<CandidateKind, number> = { own: 0, shared: 1, service: 2, provided: 3 }

/**
 * The candidates that match query, best first; without a query, in their natural order. A query
 * that names a service ("pgs" for Postgres) matches all its variables alike, so they stay in
 * alphabetical order; a query with a "." or one that names no service matches the whole path.
 */
export function rankCandidates(query: string, candidates: Candidate[]): Match[] {
  const out: Match[] = []
  for (const c of candidates) {
    const dot = c.path.indexOf('.')
    const scoped = dot > 0 && !query.includes('.') ? fuzzyMatch(query, c.path.slice(0, dot)) : null
    const m = scoped && query ? { score: scoped.score + 30, hits: scoped.hits } : fuzzyMatch(query, c.path)
    if (m) out.push({ candidate: c, score: m.score, hits: m.hits })
  }
  return out.sort(
    (a, b) =>
      b.score - a.score ||
      kindOrder[a.candidate.kind] - kindOrder[b.candidate.kind] ||
      a.candidate.path.localeCompare(b.candidate.path),
  )
}

/** A value split into text and references, each reference with whether it points at something known. */
export function splitReferences(value: string, known?: Set<string>): Array<{ text: string; ref?: string; known?: boolean }> {
  const out: Array<{ text: string; ref?: string; known?: boolean }> = []
  let last = 0
  for (const m of value.matchAll(REF_PATTERN)) {
    if (m.index > last) out.push({ text: value.slice(last, m.index) })
    const path = (m[1] ? `${m[1].trim()}.` : '') + m[2]
    out.push({ text: m[0], ref: path, known: known ? known.has(path.toLowerCase()) : true })
    last = m.index + m[0].length
  }
  if (last < value.length) out.push({ text: value.slice(last) })
  return out
}
