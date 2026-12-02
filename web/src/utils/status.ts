export type Tone = 'ok' | 'warn' | 'bad' | 'info' | 'brand' | 'muted'

const OK = new Set(['active', 'online', 'healthy', 'succeeded', 'applied', 'valid', 'synced', 'ok', 'resolved', 'enabled'])
const WARN = new Set([
  'pending',
  'queued',
  'dispatched',
  'deploying',
  'validated',
  'expiring',
  'maintenance',
  'suspended',
  'rolling_back',
  'partial_failed',
  'warning',
  'draft',
  'exhausted',
  'starting',
  'installing',
])
const BAD = new Set(['error', 'failed', 'offline', 'unhealthy', 'banned', 'expired', 'revoked', 'firing', 'critical', 'timeout'])
const INFO = new Set(['running', 'info', 'rolled_back', 'superseded'])

/** Maps a status value to a semantic tone (colour is always paired with a label). */
export function toneOf(v: string | null | undefined): Tone {
  if (!v) return 'muted'
  if (OK.has(v)) return 'ok'
  if (WARN.has(v)) return 'warn'
  if (BAD.has(v)) return 'bad'
  if (INFO.has(v)) return 'info'
  return 'muted'
}

/** CSS colour variable for a tone (for charts, dots and canvas nodes). */
export function toneColor(t: Tone): string {
  switch (t) {
    case 'ok':
      return 'var(--m-success)'
    case 'warn':
      return 'var(--m-warning)'
    case 'bad':
      return 'var(--m-danger)'
    case 'info':
      return 'var(--m-info)'
    case 'brand':
      return 'var(--m-brand)'
    default:
      return 'var(--m-text-3)'
  }
}
