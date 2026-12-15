<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowDown, ArrowUp, Boxes, Bot, Split } from '@lucide/vue'
import { formatBytes, formatNumber, formatRate } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import MeterBar from '@/components/common/MeterBar.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import type { ServerCardData } from './serverCard'
import { maskAddress, useHideAddresses } from '@/composables/useHideAddresses'

// One server in the grid. Clicking the card opens its dialog; the buttons at
// the bottom open it straight on the nodes / routing / agent tab.
const props = defineProps<{ card: ServerCardData; nodeCount: number | null; canUpgrade?: boolean }>()
const emit = defineEmits<{ open: [tab?: string]; upgrade: [] }>()
const { t } = useI18n()

const c = computed(() => props.card)
const hideAddresses = useHideAddresses()
const online = computed(() => c.value.status === 'online')
// Xray: version, and a dot for its runtime state (as the agent last reported it)
const xray = computed(() => {
  const r = c.value.xray_runtime
  const v = c.value.xray_version
  // offline: the last report says nothing about now, so only the version shows
  if (!online.value) return { text: r?.version || v || '—', tone: 'text-ink-3', dot: 'bg-line-strong', title: '' }
  if (r) {
    const version = r.version || v || ''
    if (r.running) return { text: version || t('srv.card.xrayRunning'), tone: 'text-ink-2', dot: 'bg-ok', title: t('srv.card.xrayRunning') }
    if (r.stopped) return { text: t('srv.card.xrayPaused'), tone: 'text-warn', dot: 'bg-warn', title: t('srv.card.xrayPaused') }
    // nothing to serve yet (no nodes, no error): idle, not a fault
    if (!r.error && props.nodeCount === 0) return { text: version || t('srv.card.xrayIdle'), tone: 'text-ink-3', dot: 'bg-line-strong', title: t('srv.card.xrayIdle') }
    return { text: t('srv.card.xrayStopped'), tone: 'text-bad', dot: 'bg-bad', title: r.error }
  }
  if (v === null) return { text: t('srv.card.xrayMissing'), tone: 'text-warn', dot: 'bg-warn', title: '' }
  return { text: v || '—', tone: 'text-ink-2', dot: 'bg-line-strong', title: '' }
})
// Agent: up to date with the version the panel ships, or upgradable
const agentUpgrade = computed(() => c.value.agent_upgrade)
// the configuration state only shows when it needs attention (and the agent is there to apply it)
const sync = computed(() => {
  if (!online.value) return null
  if (c.value.sync === 'failed') return { text: t('srv.card.sync.failed'), tone: 'text-bad' }
  if (c.value.sync === 'pending') return { text: t('srv.card.sync.pending'), tone: 'text-warn' }
  return null
})
const expiry = computed(() => {
  const d = c.value.expire_days
  if (d === null) return null
  if (d < 0) return { text: t('srv.expiredAgo', { n: -d }), tone: 'text-bad' }
  if (d <= 7) return { text: t('srv.expireIn', { n: d }), tone: 'text-warn' }
  return null
})
const status = computed(() => (c.value.maintenance ? 'maintenance' : c.value.status))
</script>

<template>
  <div
    role="button"
    tabindex="0"
    class="m-panel m-srv-card flex w-full flex-col text-left"
    :class="{ 'm-srv-card--off': !online }"
    @click="emit('open')"
    @keydown.enter.self="emit('open')"
  >
    <div class="flex flex-col gap-3.5 px-5 pb-4 pt-4">
      <!-- name, status, where -->
      <div class="flex flex-col gap-1">
        <div class="flex items-center gap-2">
          <span class="min-w-0 flex-1 truncate text-[15px] font-semibold text-ink">{{ c.name }}</span>
          <StatusTag :value="status" field="status" />
        </div>
        <div class="flex min-w-0 items-center gap-1.5 text-[12px] text-ink-3">
          <span v-if="c.country_code" class="mono rounded border border-line px-1 text-[10px] uppercase text-ink-2">{{
            c.country_code
          }}</span>
          <span v-if="c.region" class="truncate">{{ c.region }}</span>
          <span v-if="c.address" class="mono truncate">{{ hideAddresses ? maskAddress(c.address) : c.address }}</span>
          <span v-if="expiry" class="ml-auto flex-none" :class="expiry.tone">{{ expiry.text }}</span>
        </div>
      </div>

      <!-- live load while online; when it was last seen otherwise -->
      <div v-if="online" class="flex flex-col gap-2">
        <div class="grid grid-cols-3 gap-3 text-[11.5px]">
          <div
            v-for="m in [
              { k: 'cpu', v: c.cpu },
              { k: 'mem', v: c.mem_pct },
              { k: 'disk', v: c.disk_pct },
            ]"
            :key="m.k"
            class="flex min-w-0 flex-col gap-1"
          >
            <span class="flex justify-between text-ink-3">
              {{ t(`dash.${m.k}`) }}<span class="num text-ink-2">{{ m.v === null ? '—' : `${Math.round(m.v)}%` }}</span>
            </span>
            <MeterBar :value="m.v" :show-label="false" />
          </div>
        </div>
        <div class="num flex items-center gap-4 text-[12px] text-ink-2">
          <span class="inline-flex items-center gap-1" :title="t('srv.seriesRx')"
            ><ArrowDown :size="13" class="text-ink-3" />{{ formatRate(c.rx_rate) }}</span
          >
          <span class="inline-flex items-center gap-1" :title="t('srv.seriesTx')"
            ><ArrowUp :size="13" class="text-ink-3" />{{ formatRate(c.tx_rate) }}</span
          >
          <span v-if="c.connected_via" class="ml-auto text-[11.5px] text-ink-3">{{ enumLabel(c.connected_via) }}</span>
        </div>
      </div>
      <div v-else class="flex items-center gap-1.5 rounded-md bg-surface-3 px-2.5 py-2 text-[12px] text-ink-3">
        {{ t('srv.card.lastSeen') }}
        <TimeText v-if="c.last_heartbeat_at" :value="c.last_heartbeat_at" class="text-ink-2" />
        <span v-else>{{ t('srv.card.never') }}</span>
      </div>

      <!-- this cycle's traffic -->
      <div class="flex flex-col gap-1 text-[12px]">
        <div class="flex items-baseline justify-between gap-2">
          <span class="text-ink-3">{{ t('srv.card.periodTraffic') }}</span>
          <span class="num text-ink-2">
            <template v-if="c.quota_total">
              {{ t('srv.quotaOf', { used: formatBytes(c.quota_used), total: formatBytes(c.quota_total) }) }}
            </template>
            <template v-else>{{ formatBytes(c.quota_used) }} · {{ t('srv.noQuota') }}</template>
          </span>
        </div>
        <MeterBar v-if="c.quota_total" :value="c.quota_pct" :show-label="false" />
        <span v-if="c.quota_total" class="text-[11px] text-ink-3">{{ t('srv.card.resetDay', { day: c.quota_reset_day }) }}</span>
      </div>

      <!-- software -->
      <div class="flex flex-wrap items-center gap-1.5 text-[11.5px]">
        <span class="m-chip" :title="xray.title || undefined">
          <span class="h-1.5 w-1.5 rounded-full" :class="xray.dot" />
          Xray <span class="mono" :class="xray.tone">{{ xray.text }}</span>
        </span>
        <!-- a newer agent is available: red dot, and a click upgrades this server -->
        <button
          v-if="agentUpgrade && canUpgrade && online"
          type="button"
          class="m-chip m-chip--act"
          :title="t('srv.agentUpgradeTo', { version: agentUpgrade })"
          @click.stop="emit('upgrade')"
        >
          <span class="h-1.5 w-1.5 rounded-full bg-bad" />
          Agent <span class="mono text-ink-2">{{ c.agent_version || '—' }}</span>
          <span class="text-warn">→ {{ agentUpgrade }}</span>
        </button>
        <span v-else class="m-chip" :title="agentUpgrade ? t('srv.agentUpgradeTo', { version: agentUpgrade }) : undefined">
          <span v-if="agentUpgrade" class="h-1.5 w-1.5 rounded-full bg-bad" />
          Agent <span class="mono text-ink-2">{{ c.agent_version || '—' }}</span>
          <span v-if="agentUpgrade" class="text-warn">→ {{ agentUpgrade }}</span>
        </span>
        <span v-if="c.traffic_monitor" class="m-chip text-warn">{{ t('fields.traffic_monitor') }}</span>
        <span v-if="sync" class="m-chip" :class="sync.tone">{{ sync.text }}</span>
      </div>
    </div>

    <!-- quick ways into the dialog on a given tab -->
    <div class="mt-auto grid grid-cols-3 border-t border-line text-[12.5px]">
      <button type="button" class="m-srv-act" @click.stop="emit('open', 'nodes')">
        <Boxes :size="14" />{{ t('srv.drawer.tabNodes') }}
        <span class="num text-ink-3">{{ nodeCount === null ? '' : formatNumber(nodeCount) }}</span>
      </button>
      <button type="button" class="m-srv-act" @click.stop="emit('open', 'routing')">
        <Split :size="14" />{{ t('srv.drawer.tabRouting') }}
      </button>
      <button type="button" class="m-srv-act" @click.stop="emit('open', 'agent')"><Bot :size="14" />Agent</button>
    </div>
  </div>
</template>

<style scoped>
.m-srv-card {
  cursor: pointer;
  overflow: hidden;
  transition:
    border-color 0.15s ease,
    box-shadow 0.15s ease;
}
.m-srv-card:hover {
  border-color: var(--m-border-strong);
}
.m-srv-card:focus-visible {
  outline: 2px solid var(--m-brand);
  outline-offset: 2px;
}
.m-srv-card--off {
  background: var(--m-surface-2);
}
.m-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 1px 7px;
  border: 1px solid var(--m-border);
  border-radius: 999px;
  color: var(--m-text-3);
  white-space: nowrap;
}
.m-chip--act {
  cursor: pointer;
  background: transparent;
  font: inherit;
}
.m-chip--act:hover {
  border-color: var(--m-warning);
  color: var(--m-text);
}
.m-srv-act {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  padding: 11px 6px;
  color: var(--m-text-2);
  background: transparent;
  border: 0;
  cursor: pointer;
}
.m-srv-act + .m-srv-act {
  border-left: 1px solid var(--m-border);
}
.m-srv-act:hover {
  background: var(--m-brand-softer);
  color: var(--m-text);
}
</style>
