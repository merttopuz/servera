import type { ITheme } from '@xterm/xterm'

/** The dashboard's colour tokens the terminal uses, read from the page. */
export interface ThemeTokens {
  bg: string
  fg: string
  fgMuted: string
  danger: string
  success: string
  warning: string
}

/**
 * A full 16-colour palette for each appearance. Red, green and yellow are the dashboard's own
 * status colours (in the light appearance green is a shade darker: the token is 4:1 on this
 * background); the others are from the same system palette, chosen so every one reads on the
 * terminal's background (at least 4.5:1, checked in terminalTheme.test.ts).
 */
export function terminalTheme(t: ThemeTokens, dark: boolean): ITheme {
  const base = {
    background: t.bg,
    foreground: t.fg,
    cursor: t.fg,
    cursorAccent: t.bg,
    selectionBackground: dark ? 'rgba(255,255,255,0.22)' : 'rgba(0,0,0,0.16)',
    red: t.danger,
    green: t.success,
    yellow: t.warning,
  }
  return dark
    ? {
        ...base,
        black: '#8e8e93',
        blue: '#409cff',
        magenta: '#bf5af2',
        cyan: '#64d2ff',
        white: '#d1d1d6',
        brightBlack: '#98989d',
        brightRed: '#ff6961',
        brightGreen: '#4ae36f',
        brightYellow: '#ffd60a',
        brightBlue: '#70b4ff',
        brightMagenta: '#da8fff',
        brightCyan: '#8be4ff',
        brightWhite: t.fg,
      }
    : {
        ...base,
        green: '#1f7a35',
        black: t.fg,
        blue: '#0040dd',
        magenta: '#8944ab',
        cyan: '#00668f',
        white: t.fgMuted,
        brightBlack: '#636366',
        brightRed: '#b0000f',
        brightGreen: '#1b6b2e',
        brightYellow: '#875000',
        brightBlue: '#0034b8',
        brightMagenta: '#7a2f9a',
        brightCyan: '#005878',
        brightWhite: '#48484a',
      }
}

/** The WCAG contrast ratio of two #rrggbb colours. */
export function contrast(a: string, b: string): number {
  const lum = (hex: string) => {
    const [r, g, bl] = [1, 3, 5].map((i) => {
      const c = parseInt(hex.slice(i, i + 2), 16) / 255
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
    })
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl
  }
  const [x, y] = [lum(a), lum(b)].sort((m, n) => n - m)
  return (x + 0.05) / (y + 0.05)
}
