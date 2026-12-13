import { RuleTester } from 'eslint'
import tseslint from 'typescript-eslint'
import { describe, it } from 'vitest'
import { noInlineQueryKey } from './noInlineQueryKey.js'

RuleTester.describe = describe
RuleTester.it = it
RuleTester.itOnly = it.only

const tester = new RuleTester({ languageOptions: { parser: tseslint.parser } })
const inline = [{ messageId: 'inline' }]

tester.run('no-inline-query-key', noInlineQueryKey, {
  valid: [
    'useQuery({ queryKey: keys.nodes, queryFn: api.nodes })',
    'useQuery({ queryKey: keys.nodeMetrics(id, "24h"), queryFn })',
    'qc.invalidateQueries({ queryKey: keys.allCanvases })',
    'qc.setQueryData(keys.config(id, envId), cfg)',
    'const key = keys.config(id, envId); useQuery({ queryKey: key, queryFn })',
    // A key passed in is checked where the caller writes it.
    'function Panel({ queryKey }: { queryKey: unknown[] }) { qc.invalidateQueries({ queryKey }) }',
    'function f(queryKey: readonly unknown[]) { qc.getQueryData(queryKey) }',
    'import { someKey } from "./elsewhere"; useQuery({ queryKey: someKey, queryFn })',
    // Not a query key: a type, a pattern, a lookup of a cached query's key.
    'type Q = { queryKey: readonly unknown[] }',
    'const { queryKey } = query',
    'const isDomains = (q: Query) => q.queryKey[3] === "domains"',
    'const parts = ["a", "b"]; join(parts)',
  ],
  invalid: [
    { code: 'useQuery({ queryKey: ["node", id, "metrics"], queryFn })', errors: inline },
    { code: 'qc.invalidateQueries({ queryKey: ["canvas"] })', errors: inline },
    { code: 'useQuery({ queryKey: ["setup"] as const, queryFn })', errors: inline },
    { code: 'useQuery({ queryKey: [...keys.migration(id), "cutover"], queryFn })', errors: inline },
    { code: 'qc.setQueryData(["me"], me)', errors: inline },
    { code: 'qc.getQueryData<Me>(["me"])', errors: inline },
    { code: 'const key = ["service", id, envId, "drills"]; useQuery({ queryKey: key, queryFn })', errors: inline },
    { code: 'const queryKey = ["settings", "github"] as const; useQuery({ queryKey, queryFn })', errors: inline },
    {
      code: 'const KEY = ["account"] as const; function A() { useQuery({ queryKey: KEY, queryFn }); qc.invalidateQueries({ queryKey: KEY }) }',
      errors: [...inline, ...inline],
    },
  ],
})
