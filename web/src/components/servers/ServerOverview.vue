<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NTag } from 'naive-ui'
import type { Server } from '@/api/types'
import type { LiveMetrics } from '@/api/ops'
import { daysUntil, formatBits, formatBytes, formatDuration, formatNumber, formatRate } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import CopyText from '@/components/common/CopyText.vue'
import MeterBar from '@/components/common/MeterBar.vue'
import RefLink from '@/components/common/RefLink.vue'
import TimeText from '@/components/common/TimeText.vue'
import { pct } from '@/components/ops/metrics'
import { restartXray } from './actions'

const props = defineProps<{ server: Server; live: LiveMetrics | null; liveAt: string | null }>()
const { t } = useI18n()

const m = computed(() => props.live)
const memPct = computed(() => pct(m.value?.mem_used, m.value?.mem_total))
const diskPct = computed(() => pct(m.value?.disk_used, m.value?.disk_total))
const swapPct = computed(() => pct(m.value?.swap_used, m.value?.swap_total))
const quotaPct = computed(() =>
  props.server.monthly_quota_bytes > 0 ? (props.server.quota_used_bytes / props.server.monthly_quota_bytes) * 100 : null,
)
const expiresIn = computed(() => daysUntil(props.server.expire_at))
const missingPublicAddress = computed(
  () => props.server.status === 'online' && !props.server.comm_address && !props.server.public_ipv4 && !props.server.public_ipv6,
)
const caps = computed(() => props.server.capabilities)
// every server runs one embedded Xray
const xray = computed(() => caps.value?.cores?.xray ?? null)
const features = computed(() => {
  const c = caps.value
  if (!c) return []
  return [
    { key: 'capNftables', on: c.nftables },
    { key: 'capTc', on: c.tc },
    { key: 'capWireguard', on: c.wireguard },
    { key: 'capNginx', on: !!c.nginx, detail: c.nginx || '' },
    { key: 'capInit', on: c.systemd || !!c.init, detail: c.init === 'openrc' ? 'OpenRC' : c.init || (c.systemd ? 'systemd' : '') },
    { key: 'capTraceroute', on: c.traceroute },
    { key: 'capMtr', on: c.mtr },
    { key: 'capIpv6', on: c.ipv6 },
    { key: 'capRoot', on: c.root },
  ]
})
const fmtNum = (v: number | undefined, digits = 2) => (typeof v === 'number' ? v.toFixed(digits) : '—')
</script>

<template>
  <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
    <section class="m-panel p-5">
      <div class="mb-4 flex items-baseline justify-between gap-2">
        <h3 class="m-0 text-[14px] font-semibold">{{ t('srv.secLive') }}</h3>
        <span v-if="liveAt || server.last_heartbeat_at" class="text-[12px] text-ink-3">
          <TimeText :value="liveAt || server.last_heartbeat_at" />
        </span>
      </div>
      <div v-if="!m" class="py-6 text-center text-[13px] text-ink-3">{{ t('srv.noLiveMetrics') }}</div>
      <div v-else class="flex flex-col gap-3">
        <div class="grid grid-cols-[72px_1fr] items-center gap-x-3 gap-y-2.5 text-[13px]">
          <span class="text-ink-3">CPU</span>
          <MeterBar :value="m.cpu ?? null" />
          <span class="text-ink-3">{{ t('dash.mem') }}</span>
          <div class="flex flex-col gap-0.5">
            <MeterBar :value="memPct" />
            <span class="num text-[11.5px] text-ink-3">{{ formatBytes(m.mem_used) }} / {{ formatBytes(m.mem_total) }}</span>
          </div>
          <span class="text-ink-3">{{ t('dash.disk') }}</span>
          <div class="flex flex-col gap-0.5">
            <MeterBar :value="diskPct" />
            <span class="num text-[11.5px] text-ink-3">{{ formatBytes(m.disk_used) }} / {{ formatBytes(m.disk_total) }}</span>
          </div>
          <template v-if="m.swap_total">
            <span class="text-ink-3">{{ t('srv.swap') }}</span>
            <MeterBar :value="swapPct" />
          </template>
        </div>
        <dl class="m-kv mt-1">
          <dt>{{ t('srv.load') }}</dt>
          <dd class="num">{{ fmtNum(m.load1) }} · {{ fmtNum(m.load5) }} · {{ fmtNum(m.load15) }}</dd>
          <dt>{{ t('srv.conns') }}</dt>
          <dd class="num">TCP {{ formatNumber(m.tcp_conns ?? null) }} · UDP {{ formatNumber(m.udp_conns ?? null) }}</dd>
          <dt>{{ t('srv.chartNet') }}</dt>
          <dd class="num">↓ {{ formatRate(m.net_rx_rate) }} · ↑ {{ formatRate(m.net_tx_rate) }}</dd>
          <dt>{{ t('srv.uptime') }}</dt>
          <dd class="num">{{ formatDuration(m.uptime ?? null) }}</dd>
        </dl>
      </div>
    </section>

    <section class="m-panel p-5">
      <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('srv.secSystem') }}</h3>
      <dl class="m-kv">
        <dt>{{ t('fields.hostname') }}</dt>
        <dd class="mono">{{ server.hostname || '—' }}</dd>
        <dt>{{ t('fields.os') }}</dt>
        <dd>{{ server.os || '—' }}</dd>
        <dt>{{ t('fields.kernel') }}</dt>
        <dd class="mono">{{ server.kernel || '—' }}</dd>
        <dt>{{ t('fields.arch') }}</dt>
        <dd class="mono">{{ server.arch || '—' }}</dd>
        <dt>{{ t('fields.cpu_model') }}</dt>
        <dd>
          {{ server.cpu_model || '—' }}<span v-if="server.cpu_cores" class="num text-ink-3"> × {{ server.cpu_cores }}</span>
        </dd>
        <dt>{{ t('fields.mem_total') }}</dt>
        <dd class="num">{{ server.mem_total ? formatBytes(server.mem_total) : '—' }}</dd>
        <dt>{{ t('fields.disk_total') }}</dt>
        <dd class="num">{{ server.disk_total ? formatBytes(server.disk_total) : '—' }}</dd>
        <dt>{{ t('fields.boot_time') }}</dt>
        <dd><TimeText :value="server.boot_time" mode="both" /></dd>
        <dt>{{ t('fields.agent_version') }}</dt>
        <dd class="mono">{{ server.agent_version || '—' }}</dd>
        <dt>{{ t('fields.connected_via') }}</dt>
        <dd>{{ server.connected_via ? enumLabel(server.connected_via) : '—' }}</dd>
        <dt>{{ t('fields.connected_at') }}</dt>
        <dd><TimeText :value="server.connected_at" /></dd>
        <dt>{{ t('fields.last_heartbeat_at') }}</dt>
        <dd><TimeText :value="server.last_heartbeat_at" /></dd>
      </dl>
    </section>

    <section class="m-panel p-5">
      <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('srv.secNetwork') }}</h3>
      <NAlert v-if="missingPublicAddress" type="warning" :show-icon="false" class="mb-3 text-[12.5px]">
        {{ t('srv.missingPublicIpWarn') }}
      </NAlert>
      <dl class="m-kv">
        <dt>{{ t('fields.comm_address') }}</dt>
        <dd><CopyText v-if="server.comm_address" :text="server.comm_address" /><span v-else class="text-ink-3">—</span></dd>
        <dt>{{ t('fields.public_ipv4') }}</dt>
        <dd><CopyText v-if="server.public_ipv4" :text="server.public_ipv4" /><span v-else class="text-ink-3">—</span></dd>
        <dt>{{ t('fields.public_ipv6') }}</dt>
        <dd><CopyText v-if="server.public_ipv6" :text="server.public_ipv6" /><span v-else class="text-ink-3">—</span></dd>
        <dt>{{ t('srv.portRange') }}</dt>
        <dd class="num">{{ server.port_range_start }} – {{ server.port_range_end }}</dd>
        <dt>{{ t('fields.bandwidth_mbps') }}</dt>
        <dd class="num">{{ server.bandwidth_mbps ? formatBits((server.bandwidth_mbps * 1_000_000) / 8) : t('common.unlimited') }}</dd>
        <dt>{{ t('fields.offline_grace_sec') }}</dt>
        <dd class="num">{{ formatDuration(server.offline_grace_sec) }}</dd>
      </dl>
    </section>

    <section class="m-panel p-5">
      <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('srv.secQuota') }}</h3>
      <dl class="m-kv">
        <dt>{{ t('srv.quota') }}</dt>
        <dd>
          <div v-if="quotaPct !== null" class="flex flex-col gap-0.5">
            <MeterBar :value="quotaPct" />
            <span class="num text-[11.5px] text-ink-3">
              {{ t('srv.quotaOf', { used: formatBytes(server.quota_used_bytes), total: formatBytes(server.monthly_quota_bytes) }) }}
            </span>
          </div>
          <span v-else class="num">{{ formatBytes(server.quota_used_bytes) }} · {{ t('srv.noQuota') }}</span>
        </dd>
        <dt>{{ t('fields.quota_reset_day') }}</dt>
        <dd class="num">{{ server.quota_reset_day || '—' }}</dd>
        <dt>{{ t('fields.quota_cycle_start') }}</dt>
        <dd><TimeText :value="server.quota_cycle_start" mode="date" /></dd>
        <dt>{{ t('fields.expire_at') }}</dt>
        <dd>
          <template v-if="server.expire_at">
            <TimeText :value="server.expire_at" mode="date" />
            <span
              v-if="expiresIn !== null"
              class="ml-2 text-[12px]"
              :class="expiresIn < 0 ? 'text-bad' : expiresIn <= 7 ? 'text-warn' : 'text-ink-3'"
            >
              {{ expiresIn < 0 ? t('srv.expiredAgo', { n: -expiresIn }) : t('srv.expireIn', { n: expiresIn }) }}
            </span>
          </template>
          <span v-else class="text-ink-3">—</span>
        </dd>
        <dt>{{ t('fields.renew_note') }}</dt>
        <dd>{{ server.renew_note || '—' }}</dd>
      </dl>
    </section>

    <section class="m-panel p-5">
      <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('srv.secCapabilities') }}</h3>
      <div v-if="!caps" class="py-4 text-[13px] text-ink-3">{{ t('srv.noCapabilities') }}</div>
      <div v-else class="flex flex-col gap-4">
        <div class="flex flex-wrap items-center gap-2 text-[13px]">
          <span class="m-eyebrow">{{ t('srv.capCore') }}</span>
          <span class="font-medium">Xray</span>
          <span v-if="xray?.installed" class="mono text-ink-2">{{ xray.version || '—' }}</span>
          <span v-else class="text-ink-3">{{ t('srv.notInstalled') }}</span>
          <NButton v-if="xray?.installed && server.status === 'online'" size="tiny" quaternary class="ml-auto" @click="restartXray(server)">
            {{ t('srv.restartXray') }}
          </NButton>
        </div>
        <div class="flex flex-wrap gap-1.5">
          <span
            v-for="f in features"
            :key="f.key"
            class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[12px]"
            :class="f.on ? 'border-line bg-ok-soft text-ok' : 'border-line bg-surface-2 text-ink-3 line-through'"
          >
            {{ t(`srv.${f.key}`) }}<span v-if="f.detail" class="mono no-underline">{{ f.detail }}</span>
          </span>
        </div>
        <dl class="m-kv">
          <dt>{{ t('srv.capContainer') }}</dt>
          <dd class="mono">{{ caps.container || '—' }}</dd>
          <dt>{{ t('srv.capPackageManager') }}</dt>
          <dd class="mono">{{ caps.package_manager || '—' }}</dd>
          <dt>{{ t('srv.capForwardEngines') }}</dt>
          <dd>{{ (caps.forward_engines ?? []).map((e) => enumLabel(e)).join(' · ') || '—' }}</dd>
        </dl>
      </div>
    </section>

    <section class="m-panel p-5">
      <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('srv.secLabels') }}</h3>
      <dl class="m-kv">
        <dt>{{ t('srv.group') }}</dt>
        <dd><RefLink :id="server.group_id" resource="server-groups" /></dd>
        <dt>{{ t('srv.region') }}</dt>
        <dd>
          <span v-if="server.country_code" class="mono mr-1.5 rounded border border-line px-1 text-[10.5px] uppercase">{{
            server.country_code
          }}</span>
          {{ server.region || (server.country_code ? '' : '—') }}
        </dd>
        <dt>{{ t('srv.tags') }}</dt>
        <dd class="flex flex-wrap gap-1">
          <NTag v-for="tag in server.tags ?? []" :key="tag" size="small" :bordered="false">{{ tag }}</NTag>
          <span v-if="!(server.tags ?? []).length" class="text-ink-3">—</span>
        </dd>
        <dt>{{ t('srv.roles') }}</dt>
        <dd class="flex flex-wrap gap-1">
          <NTag v-for="r in server.roles ?? []" :key="r" size="small" type="warning" :bordered="false">{{ enumLabel(r) }}</NTag>
          <span v-if="!(server.roles ?? []).length" class="text-ink-3">—</span>
        </dd>
        <dt>{{ t('srv.remark') }}</dt>
        <dd class="m-prewrap">{{ server.remark || '—' }}</dd>
      </dl>
    </section>
  </div>
</template>
