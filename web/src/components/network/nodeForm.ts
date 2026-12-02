import { h } from 'vue'
import type { Node, ResourceRow } from '@/api/types'
import type { FormFieldContext, FormFieldOverride } from '@/components/resource/types'
import RatioInput from './RatioInput.vue'

// Generic node form (types other than the direct node of an inbound, which the
// node wizard edits). Which reference fields a type uses mirrors the backend
// validation of node types.

export const INBOUND_TYPES = ['direct', 'route_sub', 'dedicated_exit', 'split', 'server_chain']
const TARGET_TYPES = ['relay', 'port_forward', 'multi_hop', 'leased_line', 'client_chain', 'load_balance', 'high_availability']
const CHAIN_TYPES = ['relay', 'port_forward', 'multi_hop', 'leased_line', 'load_balance', 'high_availability']
const typeOf = (c: FormFieldContext) => String(c.model.type ?? '')
const unless = (types: string[]) => (c: FormFieldContext) => !types.includes(typeOf(c))

/** The auto-created direct node of an inbound: edited together with its inbound in the node wizard. */
export function isInboundNode(row: ResourceRow | Node): boolean {
  const n = row as Node
  return n.type === 'direct' && !!n.inbound_id && !n.parent_node_id
}

type T = (key: string) => string

// one multiplier, typed as a number, for both directions
function ratioField(t: T): FormFieldOverride {
  return {
    label: t('node.ratio'),
    render: (c: FormFieldContext) =>
      h(RatioInput, {
        num: Number(c.model.ratio_down_num ?? 1),
        den: Number(c.model.ratio_down_den ?? 1),
        'onUpdate:num': (n: number) => {
          c.model.ratio_up_num = n
          c.model.ratio_down_num = n
        },
        'onUpdate:den': (d: number) => {
          c.model.ratio_up_den = d
          c.model.ratio_down_den = d
        },
      }),
  }
}

export function nodeFormOverrides(t: T): Record<string, FormFieldOverride> {
  return {
    type: { help: t('node.typeHint') },
    inbound_id: { hidden: unless(INBOUND_TYPES), help: t('node.inboundHint') },
    target_node_id: { hidden: unless(TARGET_TYPES), help: t('node.targetHint') },
    chain_id: { hidden: unless(CHAIN_TYPES) },
    forward_rule_id: { hidden: unless(['relay', 'port_forward', 'multi_hop', 'leased_line']) },
    external_node_id: { hidden: unless(['external']) },
    client_chain: { hidden: unless(['client_chain']), help: t('node.clientChainHint') },
    outbound_id: { hidden: unless(INBOUND_TYPES), help: t('node.outboundHint') },
    routing_policy_id: { hidden: unless(INBOUND_TYPES) },
    server_id: {
      hidden: (c) => INBOUND_TYPES.includes(typeOf(c)) || ['external', 'client_chain'].includes(typeOf(c)),
      help: t('node.serverHint'),
    },
    host: { help: t('node.hostHint') },
    port: { help: t('node.portHint') },
    ratio_up_num: ratioField(t),
    ratio_up_den: { hidden: () => true },
    ratio_down_num: { hidden: () => true },
    ratio_down_den: { hidden: () => true },
    billing_point: { help: t('node.billingPointHint') },
    share_overrides: { help: t('node.shareOverridesHint') },
  }
}
