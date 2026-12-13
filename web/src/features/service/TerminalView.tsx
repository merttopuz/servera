import { FitAddon } from '@xterm/addon-fit'
import { Terminal, type ITheme } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { useEffect, useLayoutEffect, useRef } from 'react'
import { terminalTheme } from './terminalTheme'
import { execURL, fromBase64, toBase64, type ExecMessage, type TerminalMode } from './terminalProtocol'

export type { TerminalMode } from './terminalProtocol'

export type TerminalState =
  | { kind: 'connecting' }
  | { kind: 'open' }
  /** noShell: the shell could not start (exit 127 before anything was typed): the image has none. */
  | { kind: 'ended'; code?: number; noShell?: boolean }
  | { kind: 'error'; message: string }

/** The terminal's colours from the dashboard's own, so it follows the light and dark appearance. */
function themeFromPage(): ITheme {
  const css = getComputedStyle(document.documentElement)
  const v = (name: string) => css.getPropertyValue(name).trim()
  const tokens = { bg: v('--bg-subtle'), fg: v('--fg'), fgMuted: v('--fg-muted'), danger: v('--danger'), success: v('--success'), warning: v('--warning') }
  return terminalTheme(tokens, document.documentElement.dataset.theme !== 'light')
}

/**
 * One session: a terminal sized to its box, connected to the service's container. A new session is
 * a new component (the parent changes its key), so nothing is reused across reconnects.
 */
export default function TerminalView({
  serviceId,
  environmentId,
  mode,
  replica,
  onState,
}: {
  serviceId: string
  environmentId: string
  mode: TerminalMode
  replica: number
  onState: (s: TerminalState) => void
}) {
  const box = useRef<HTMLDivElement>(null)
  const report = useRef(onState)
  useLayoutEffect(() => {
    report.current = onState
  })

  useEffect(() => {
    const el = box.current
    if (!el) return
    const term = new Terminal({
      cursorBlink: true,
      fontFamily: getComputedStyle(document.documentElement).getPropertyValue('--font-mono').trim() || 'monospace',
      fontSize: 13,
      lineHeight: 1.2,
      scrollback: 5000,
      theme: themeFromPage(),
      // A program that picks its own colours (a prompt, ls, htop) stays readable on either background.
      minimumContrastRatio: 4.5,
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(el)
    fit.fit()
    term.focus()

    let opened = false
    let typed = false
    let finished = false
    const finish = (s: TerminalState) => {
      if (finished) return
      finished = true
      report.current(s)
    }
    report.current({ kind: 'connecting' })

    const ws = new WebSocket(execURL(serviceId, environmentId, mode, replica, term.cols, term.rows))
    const send = (m: object) => {
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(m))
    }
    ws.onopen = () => {
      opened = true
      report.current({ kind: 'open' })
      send({ type: 'resize', cols: term.cols, rows: term.rows })
    }
    ws.onmessage = (ev) => {
      let m: ExecMessage
      try {
        m = JSON.parse(String(ev.data)) as ExecMessage
      } catch {
        return
      }
      if ((m.type === 'stdout' || m.type === 'stderr') && m.data) term.write(fromBase64(m.data))
      else if (m.type === 'exit') {
        term.write(`\r\n\x1b[2m[session ended, exit code ${m.code ?? 0}]\x1b[0m\r\n`)
        finish({ kind: 'ended', code: m.code, noShell: mode === 'shell' && m.code === 127 && !typed })
      } else if (m.type === 'error') finish({ kind: 'error', message: m.message || 'The terminal could not start.' })
    }
    ws.onclose = () => {
      if (opened) finish({ kind: 'ended' })
      // The server answers a refused request (no running deployment, a database client for a
      // non-admin, a missing replica) before the upgrade, which a browser cannot read.
      else
        finish({
          kind: 'error',
          message:
            mode === 'db'
              ? 'Could not open the database client: it needs a project admin and a running database.'
              : 'Could not open a shell: the service may not be running, or you may not have access.',
        })
    }

    const input = term.onData((d) => {
      typed = true
      send({ type: 'stdin', data: toBase64(d) })
    })
    const resized = term.onResize(({ cols, rows }) => send({ type: 'resize', cols, rows }))
    const ro = new ResizeObserver(() => {
      try {
        fit.fit()
      } catch {
        // the box is hidden or has no size yet
      }
    })
    ro.observe(el)
    const themeWatch = new MutationObserver(() => {
      term.options.theme = themeFromPage()
    })
    themeWatch.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })

    return () => {
      finished = true
      themeWatch.disconnect()
      ro.disconnect()
      input.dispose()
      resized.dispose()
      ws.onopen = ws.onmessage = ws.onclose = null
      if (ws.readyState === WebSocket.OPEN) send({ type: 'eof' })
      ws.close()
      term.dispose()
    }
  }, [serviceId, environmentId, mode, replica])

  // letter-spacing: the page's slight negative tracking (for Inter) made xterm measure a cell
  // narrower than the glyphs it then draws, which cut the last column off.
  return <div ref={box} className="h-full w-full [letter-spacing:normal]" aria-label="Terminal" />
}
