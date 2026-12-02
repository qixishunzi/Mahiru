<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Handle, Position } from '@vue-flow/core'
import { CircleAlert, Gauge, Layers, LogIn, LogOut, Repeat, Server, TriangleAlert } from '@lucide/vue'
import type { ChainNodeData } from './chainModel'
import RefLink from '@/components/common/RefLink.vue'
import { enumLabel } from '@/utils/labels'
import { formatBytes, formatLimitRate, formatPercent, formatRate } from '@/utils/format'

const props = defineProps<{ id: string; data: ChainNodeData }>()
const { t } = useI18n()

const node = computed(() => props.data.node)
const kind = computed(() => node.value.kind)
const members = computed(() => node.value.members ?? [])
const shownMembers = computed(() => members.value.slice(0, 4))
const errors = computed(() => props.data.issues.filter((i) => i.level === 'error'))
const warnings = computed(() => props.data.issues.filter((i) => i.level !== 'error'))
const title = computed(() => node.value.label || `${enumLabel(kind.value)} · ${node.value.id}`)

const exitResource = computed(() => {
  const x = node.value.exit
  if (!x) return null
  if (x.type === 'node' && x.node_id) return { res: 'nodes', id: x.node_id }
  if (x.type === 'inbound' && x.inbound_id) return { res: 'inbounds', id: x.inbound_id }
  if (x.type === 'external_node' && x.external_node_id) return { res: 'external-nodes', id: x.external_node_id }
  return null
})
const exitAddress = computed(() => {
  const x = node.value.exit
  return x?.type === 'address' && x.address ? `${x.address}${x.port ? `:${x.port}` : ''}` : ''
})

const limits = computed(() => {
  const n = node.value
  const out: string[] = []
  if (n.speed_limit_bps) out.push(formatLimitRate(n.speed_limit_bps))
  if (n.quota_bytes) out.push(formatBytes(n.quota_bytes))
  if (n.conn_limit) out.push(`${n.conn_limit} ${t('chain.node.conns')}`)
  return out
})

function memPct(used?: number | null, total?: number | null): number | null {
  return used && total ? (used / total) * 100 : null
}
</script>

<template>
  <div
    class="m-cnode"
    :class="[
      `m-cnode--${kind}`,
      { 'm-cnode--selected': data.selected, 'm-cnode--error': errors.length, 'm-cnode--warn': !errors.length && warnings.length },
    ]"
  >
    <Handle v-if="kind !== 'entry'" type="target" :position="Position.Left" class="m-handle" :connectable="!data.readonly" />
    <Handle v-if="kind !== 'exit'" type="source" :position="Position.Right" class="m-handle" :connectable="!data.readonly" />

    <div class="flex items-center justify-between gap-2 px-3 pt-2.5">
      <span class="m-cnode__kind">
        <LogIn v-if="kind === 'entry'" :size="12" />
        <Repeat v-else-if="kind === 'relay'" :size="12" />
        <LogOut v-else :size="12" />
        {{ enumLabel(kind) }}
      </span>
      <span class="flex items-center gap-1">
        <span v-if="errors.length" class="m-cnode__badge m-cnode__badge--bad" :title="errors.map((i) => i.message || i.code).join('\n')">
          <CircleAlert :size="11" />{{ errors.length }}
        </span>
        <span v-if="warnings.length" class="m-cnode__badge m-cnode__badge--warn" :title="warnings.map((i) => i.message || i.code).join('\n')">
          <TriangleAlert :size="11" />{{ warnings.length }}
        </span>
      </span>
    </div>
    <div class="truncate px-3 pb-1.5 pt-0.5 text-[13px] font-semibold text-ink" :title="title">{{ title }}</div>

    <div class="border-t border-line px-3 py-2 text-[12px]">
      <template v-if="kind === 'exit'">
        <div class="text-[11px] text-ink-3">{{ node.exit ? t(`chain.node.exitTypes.${node.exit.type}`) : '' }}</div>
        <div v-if="exitResource" class="truncate text-ink">
          <RefLink :id="exitResource.id" :resource="exitResource.res" :link="false" />
        </div>
        <div v-else-if="exitAddress" class="mono truncate text-ink">{{ exitAddress }}</div>
        <div v-else class="text-bad">{{ t('chain.node.noTarget') }}</div>
      </template>
      <template v-else>
        <div v-if="!members.length" class="text-bad">{{ t('chain.node.noMembers') }}</div>
        <ul v-else class="m-0 flex list-none flex-col gap-0.5 p-0">
          <li v-for="(m, i) in shownMembers" :key="i" class="flex min-w-0 items-center gap-1.5">
            <Layers v-if="m.server_group_id" :size="12" class="flex-none text-ink-3" />
            <Server v-else :size="12" class="flex-none text-ink-3" />
            <span class="min-w-0 flex-1 truncate text-ink">
              <RefLink v-if="m.server_group_id" :id="m.server_group_id" resource="server-groups" :link="false" />
              <RefLink v-else :id="m.server_id" resource="servers" :link="false" />
            </span>
            <span v-if="(m.weight ?? 1) !== 1" class="num flex-none text-ink-3">×{{ m.weight }}</span>
            <span v-if="m.backup" class="m-cnode__tag">{{ t('chain.node.backup') }}</span>
          </li>
          <li v-if="members.length > shownMembers.length" class="text-ink-3">+{{ members.length - shownMembers.length }}</li>
        </ul>
      </template>
    </div>

    <div v-if="kind !== 'exit'" class="flex flex-wrap items-center gap-1 border-t border-line px-3 py-1.5 text-[11px] text-ink-3">
      <span class="num">{{ node.listen_port ? t('chain.node.port', { port: node.listen_port }) : t('chain.node.autoPort') }}</span>
      <span>·</span>
      <span>{{ enumLabel(node.engine || 'userspace') }}</span>
      <template v-for="l in limits" :key="l">
        <span>·</span>
        <span class="num">{{ l }}</span>
      </template>
    </div>

    <div v-if="data.liveOn" class="border-t border-line bg-surface-2 px-3 py-1.5 text-[11px]">
      <div v-if="!data.live.length" class="text-ink-3">{{ t('chain.node.noLive') }}</div>
      <div v-for="h in data.live" :key="h.rule_id ?? h.server_id" class="flex items-center gap-1.5 py-0.5">
        <span
          class="h-1.5 w-1.5 flex-none rounded-full"
          :style="{ background: h.healthy === false ? 'var(--m-danger)' : h.healthy ? 'var(--m-success)' : 'var(--m-text-3)' }"
          :title="h.healthy === false ? t('chain.node.unhealthy') : h.healthy ? t('chain.node.healthy') : ''"
        />
        <span class="min-w-0 flex-1 truncate text-ink-2">{{ h.server_name || h.server_id }}</span>
        <span v-if="h.cpu !== undefined && h.cpu !== null" class="num inline-flex items-center gap-0.5 text-ink-3" :title="t('chain.node.cpu')">
          <Gauge :size="10" />{{ formatPercent(h.cpu) }}
        </span>
        <span v-if="memPct(h.mem_used, h.mem_total) !== null" class="num text-ink-3" :title="t('chain.node.mem')">
          {{ formatPercent(memPct(h.mem_used, h.mem_total)) }}
        </span>
        <span v-if="h.rate_up !== undefined || h.rate_down !== undefined" class="num text-ink-3">
          ↑{{ formatRate(h.rate_up ?? 0, 1) }} ↓{{ formatRate(h.rate_down ?? 0, 1) }}
        </span>
        <span v-if="h.conns !== undefined" class="num text-ink-3" :title="t('chain.node.conns')">{{ h.conns }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.m-cnode {
  width: 232px;
  background: var(--m-surface);
  border: 1px solid var(--m-border-strong);
  border-radius: 8px;
  color: var(--m-text);
  font-size: 12px;
  transition:
    border-color 0.12s ease,
    box-shadow 0.12s ease;
}
.m-cnode--selected {
  border-color: var(--m-brand);
  box-shadow: 0 0 0 3px var(--m-brand-soft);
}
.m-cnode--error {
  border-left: 3px solid var(--m-danger);
}
.m-cnode--warn {
  border-left: 3px solid var(--m-warning);
}
.m-cnode__kind {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.06em;
  text-transform: uppercase;
}
.m-cnode--entry .m-cnode__kind {
  color: var(--m-brand-ink);
}
.m-cnode--relay .m-cnode__kind {
  color: var(--m-series-1);
}
.m-cnode--exit .m-cnode__kind {
  color: var(--m-series-4);
}
.m-cnode__badge {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  height: 16px;
  padding: 0 4px;
  border-radius: 3px;
  font-size: 10.5px;
  font-weight: 600;
}
.m-cnode__badge--bad {
  color: var(--m-danger);
  background: var(--m-danger-soft);
}
.m-cnode__badge--warn {
  color: var(--m-warning);
  background: var(--m-warning-soft);
}
.m-cnode__tag {
  flex: none;
  padding: 0 4px;
  border-radius: 3px;
  font-size: 10px;
  color: var(--m-text-2);
  background: var(--m-surface-3);
}
.m-handle {
  width: 10px;
  height: 10px;
  background: var(--m-surface);
  border: 2px solid var(--m-brand);
}
</style>
