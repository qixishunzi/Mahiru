import { tOr } from '@/i18n'
import { fieldLabel } from '@/utils/labels'

/** Label of a capability-registry field name ("reality.dest" → netc.cap.reality_dest). */
export function capLabel(name: string): string {
  return tOr(`netc.cap.${name.replace(/\./g, '_')}`, fieldLabel(name.split('.').pop() ?? name))
}

/** Help text of a registry `help` key (netc.help.<key>); empty when unknown. */
export function capHelp(help: string | null | undefined): string {
  if (!help) return ''
  return tOr(`netc.help.${help}`, '')
}
