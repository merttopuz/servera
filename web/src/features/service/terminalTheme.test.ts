/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { contrast, terminalTheme, type ThemeTokens } from './terminalTheme'

// Read as text: the test checks the colours the dashboard actually ships.
const css = readFileSync(new URL('../../index.css', import.meta.url), 'utf8')

/** The tokens of one appearance block of index.css. */
function tokens(light: boolean): ThemeTokens {
  const start = css.indexOf(`[data-theme='${light ? 'light' : 'dark'}']`)
  const block = css.slice(start, css.indexOf('}', start))
  const v = (name: string) => {
    const m = block.match(new RegExp(`--${name}:\\s*(#[0-9a-fA-F]{6})`))
    if (!m) throw new Error(`--${name} not found`)
    return m[1]
  }
  return { bg: v('bg-subtle'), fg: v('fg'), fgMuted: v('fg-muted'), danger: v('danger'), success: v('success'), warning: v('warning') }
}

const ANSI = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'] as const
const NAMES = [...ANSI, ...ANSI.map((c) => `bright${c[0].toUpperCase()}${c.slice(1)}`)]

describe('terminalTheme', () => {
  for (const light of [false, true]) {
    it(`gives every ANSI colour 4.5:1 on the ${light ? 'light' : 'dark'} background`, () => {
      const t = tokens(light)
      const theme = terminalTheme(t, !light) as Record<string, string>
      for (const name of NAMES) {
        expect(theme[name], name).toMatch(/^#[0-9a-f]{6}$/i)
        expect(contrast(theme[name], t.bg), `${name} ${theme[name]} on ${t.bg}`).toBeGreaterThanOrEqual(4.5)
      }
    })
  }
})
