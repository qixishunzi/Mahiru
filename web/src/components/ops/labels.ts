import { tOr } from '@/i18n'

/** "core.install" → localized task kind label (falls back to the raw kind). */
export function taskKindLabel(kind: string | null | undefined): string {
  if (!kind) return '—'
  return tOr(`task.kinds.${kind.replace(/[.-]/g, '_')}`, kind)
}

export function taskParamLabel(name: string): string {
  return tOr(`task.param.${name}`, name)
}

export function speedKindLabel(kind: string | null | undefined): string {
  if (!kind) return '—'
  return tOr(`spd.kinds.${kind}`, kind)
}

export function speedTargetKindLabel(kind: string | null | undefined): string {
  if (!kind) return '—'
  return tOr(`spd.targetKinds.${kind}`, kind)
}

/** Resource name for a speed-test target kind (for reference links). */
export function speedTargetResource(kind: string): string | null {
  switch (kind) {
    case 'node':
      return 'nodes'
    case 'outbound':
      return 'outbounds'
    case 'chain':
      return 'forward-chains'
    case 'external_node':
      return 'external-nodes'
    default:
      return null
  }
}
