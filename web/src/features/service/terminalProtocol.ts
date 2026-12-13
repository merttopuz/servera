// The exec WebSocket's protocol (internal/server/exec.go), shared by the terminal and its tests.

export type TerminalMode = 'shell' | 'db'

/** The exec WebSocket's messages (internal/server/exec.go). */
export interface ExecMessage {
  type: 'stdout' | 'stderr' | 'exit' | 'error'
  data?: string
  code?: number
  message?: string
}

const encoder = new TextEncoder()

export function toBase64(text: string): string {
  let bin = ''
  for (const b of encoder.encode(text)) bin += String.fromCharCode(b)
  return btoa(bin)
}

export function fromBase64(data: string): Uint8Array {
  const bin = atob(data)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}

export function execURL(
  serviceId: string,
  environmentId: string,
  mode: TerminalMode,
  replica: number,
  cols: number,
  rows: number,
  loc: Pick<Location, 'protocol' | 'host'> = location,
): string {
  const params = new URLSearchParams({
    environment: environmentId,
    mode,
    tty: '1',
    replica: String(replica),
    cols: String(cols),
    rows: String(rows),
  })
  const scheme = loc.protocol === 'https:' ? 'wss' : 'ws'
  return `${scheme}://${loc.host}/api/v1/services/${serviceId}/exec?${params}`
}
