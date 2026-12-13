import { describe, expect, it } from 'vitest'
import { execURL, fromBase64, toBase64 } from './terminalProtocol'

describe('terminal protocol', () => {
  it('round-trips UTF-8 input through base64', () => {
    const text = 'ls -la ~/çğü ✓\r'
    expect(new TextDecoder().decode(fromBase64(toBase64(text)))).toBe(text)
  })

  it('decodes raw bytes, including ones that are not valid UTF-8 alone', () => {
    expect(Array.from(fromBase64(btoa(String.fromCharCode(0x1b, 0x5b, 0xe2, 0x9c))))).toEqual([0x1b, 0x5b, 0xe2, 0x9c])
  })

  it('builds the exec URL with a TTY, the replica and the size', () => {
    const u = new URL(execURL('svc', 'env', 'db', 1, 120, 40, { protocol: 'https:', host: 'servera.example.com' }))
    expect(u.protocol).toBe('wss:')
    expect(u.host).toBe('servera.example.com')
    expect(u.pathname).toBe('/api/v1/services/svc/exec')
    expect(Object.fromEntries(u.searchParams)).toEqual({ environment: 'env', mode: 'db', tty: '1', replica: '1', cols: '120', rows: '40' })
  })

  it('uses ws on a plain HTTP installation', () => {
    expect(execURL('svc', 'env', 'shell', 0, 80, 24, { protocol: 'http:', host: 'servera.localhost' })).toMatch(/^ws:\/\/servera\.localhost\//)
  })
})
