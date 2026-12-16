<script setup lang="ts">
import { computed, h, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDataTable, NSwitch, NTabPane, NTabs, NTag, type DataTableColumns } from 'naive-ui'
import { Copy, Gauge, Pencil, Trash2 } from '@lucide/vue'
import type { Inbound, Node, SpeedtestResult } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { speedtestApi } from '@/api/ops'
import { useAuthStore } from '@/stores/auth'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { confirmResourceDelete } from '@/composables/useResourceDelete'
import { feedback, reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import { formatLatency, formatLimitRate, formatNodeLatency, formatRatio } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import RefLink from '@/components/common/RefLink.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import { speedKindLabel } from '@/components/ops/labels'
import NodeRelationsPanel from './NodeRelationsPanel.vue'
import NodeSharePanel from './NodeSharePanel.vue'
import FrontProxyTemplates from './FrontProxyTemplates.vue'
import { normalizeTransport } from './inboundWizard'
import { countryFlag, hostPort } from './display'
import { isRunning, openWorkbench } from './useSpeedWorkbench'
import AppDialog from '@/components/common/AppDialog.vue'
import { stackColumns } from '@/utils/stackColumns'

// One node: what it is and where it runs, its speed-test history and its
// share link. Editing opens the node wizard (or the generic form).
const props = defineProps<{ show: boolean; nodeId: string | null; tab: string; refreshKey?: number }>()
const emit = defineEmits<{ 'update:show': [boolean]; 'update:tab': [string]; edit: [Node]; clone: [Node]; changed: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const { isMobile } = useBreakpoint()

const node = shallowRef<Node | null>(null)
const loading = ref(false)
const error = shallowRef<unknown>(null)

async function load() {
  if (!props.nodeId) return
  loading.value = true
  error.value = null
  try {
    node.value = await resourceApi.get<Node>('nodes', props.nodeId)
  } catch (e) {
    error.value = e
  } finally {
    loading.value = false
  }
}

// --- TLS by the admin's own reverse proxy: its configs stay one tab away ---
const external = computed(() => node.value?.share_overrides?.tls === 'external' && !!node.value?.inbound_id)
const inbound = shallowRef<Inbound | null>(null)
watch(
  () => (external.value ? node.value?.inbound_id : null),
  async (id) => {
    inbound.value = null
    if (!id) return
    try {
      inbound.value = await resourceApi.get<Inbound>('inbounds', id)
    } catch {
      // the tab then shows the domain with placeholder values
    }
  },
)
const front = computed(() => {
  const ib = inbound.value
  const tr = normalizeTransport(ib?.transport?.type)
  return {
    domain: String(node.value?.share_overrides?.sni ?? ''),
    port: ib?.port ?? 0,
    transport: tr,
    path: String((tr === 'grpc' ? ib?.transport?.service_name : ib?.transport?.path) ?? ''),
  }
})

// --- speed-test history ------------------------------------------------------
const history = shallowRef<SpeedtestResult[]>([])
const historyLoading = ref(false)
const historyError = shallowRef<unknown>(null)
async function loadHistory() {
  if (!props.nodeId) return
  historyLoading.value = true
  historyError.value = null
  try {
    history.value = (await speedtestApi.results({ target_id: props.nodeId, page_size: 100 })).items
  } catch (e) {
    historyError.value = e
  } finally {
    historyLoading.value = false
  }
}

watch(
  () => [props.show, props.nodeId, props.refreshKey] as const,
  ([show, id], prev) => {
    if (!show || !id) return
    const sameNode = !!prev && prev[0] && prev[1] === id && node.value?.id === id
    if (!sameNode) {
      node.value = null
      history.value = []
      void loadHistory()
    }
    void load()
  },
  { immediate: true },
)

const toggling = ref(false)
async function toggleEnabled(on: boolean) {
  const n = node.value
  if (!n || toggling.value) return
  toggling.value = true
  try {
    node.value = await resourceApi.update<Node>('nodes', n.id, { enabled: on })
    feedback.success(t('resource.updated'))
    emit('changed')
  } catch (e) {
    reportError(e)
  } finally {
    toggling.value = false
  }
}

async function remove() {
  const n = node.value
  if (!n) return
  if (await confirmResourceDelete('nodes', n.id, n.name)) {
    emit('changed')
    emit('update:show', false)
  }
}

defineExpose({ reload: load })

const running = computed(() => !!props.nodeId && isRunning(props.nodeId))
// refresh history and the stored health once a test of this node finishes
watch(
  running,
  (s, prev) => {
    if (prev && !s) {
      void loadHistory()
      void load()
      emit('changed')
    }
  },
)

const canShare = computed(() => auth.can('users:credentials'))
const canSpeed = computed(() => auth.can('speedtests:write'))
const tabs = computed(() => {
  const out = [{ name: 'overview', label: t('nodew.drawer.tabOverview') }]
  if (auth.can('speedtests:read')) out.push({ name: 'speed', label: t('nodew.drawer.tabSpeed') })
  if (canShare.value) out.push({ name: 'share', label: t('nodew.drawer.tabShare') })
  if (external.value) out.push({ name: 'front', label: t('front.configs') })
  return out
})
const activeTab = computed(() => (tabs.value.some((x) => x.name === props.tab) ? props.tab : 'overview'))

const columns = computed<DataTableColumns<SpeedtestResult>>(() => [
  { key: 'at', title: t('spd.at'), width: 120, sorter: (a, b) => a.at.localeCompare(b.at), render: (r) => h(TimeText, { value: r.at }) },
  { key: 'kind', title: t('spd.kind'), width: 130, render: (r) => modeLabel(r) },
  {
    key: 'server_id',
    title: t('nspd.source'),
    minWidth: 130,
    render: (r) => (r.server_id ? h(RefLink, { resource: 'servers', id: r.server_id }) : h('span', t('nspd.panelSource'))),
  },
  { key: 'ok', title: t('spd.ok'), width: 108, render: (r) => h(StatusTag, { value: r.ok ? 'succeeded' : 'failed' }) },
  {
    key: 'down_bps',
    title: t('nspd.speed'),
    width: 110,
    sorter: (a, b) => a.down_bps - b.down_bps,
    render: (r) => h('span', { class: 'num' }, r.ok && r.down_bps > 0 ? formatLimitRate(r.down_bps, '—') : '—'),
  },
  {
    key: 'latency_ms',
    title: t('spd.latency'),
    width: 90,
    sorter: (a, b) => (a.ok && a.latency_ms > 0 ? a.latency_ms : 1e9) - (b.ok && b.latency_ms > 0 ? b.latency_ms : 1e9),
    render: (r) => h('span', { class: 'num' }, r.ok && r.latency_ms > 0 ? formatLatency(r.latency_ms) : '—'),
  },
  { key: 'egress_ip', title: t('spd.egress'), width: 130, render: (r) => h('span', { class: 'mono text-[12px]' }, r.egress_ip || '—') },
  {
    key: 'error',
    title: t('spd.error'),
    minWidth: 140,
    render: (r) =>
      r.error
        ? h('span', { class: 'block max-w-[220px] truncate text-bad', title: r.error }, r.error)
        : h('span', { class: 'text-ink-3' }, '—'),
  },
])

/** Node tests show what they measured; other kinds their kind. */
function modeLabel(r: SpeedtestResult): string {
  const mode = r.detail?.mode
  if (mode === 'speed') return r.detail?.threads ? `${t('nspd.speed')} · ${t('nspd.threadsN', { n: r.detail.threads })}` : t('nspd.speed')
  if (mode === 'latency') return t('nspd.latency')
  return speedKindLabel(r.kind)
}

const width = computed(() => (isMobile.value ? '100%' : 'min(760px, 94vw)'))
const flag = computed(() => countryFlag(node.value?.country_code))
</script>

<template>
  <AppDialog :show="show" :width="width" fixed-height @update:show="emit('update:show', $event)">
    <template #header>
      <div v-if="node" class="flex min-w-0 flex-col gap-1">
        <div class="flex min-w-0 flex-wrap items-center gap-2">
          <span class="truncate text-[17px] font-semibold">{{ node.name }}</span>
          <StatusTag :value="node.health || 'unknown'" />
          <NTag v-if="!node.enabled" size="small" :bordered="false">{{ t('common.disabled') }}</NTag>
          <NTag v-if="node.maintenance" size="small" type="warning" :bordered="false">{{ t('srv.maintenanceBadge') }}</NTag>
        </div>
        <div class="flex flex-wrap items-center gap-x-3 text-[12px] font-normal text-ink-3">
          <span>{{ enumLabel(node.type) }}</span>
          <span v-if="node.region || flag">{{ flag }} {{ node.region || node.country_code }}</span>
        </div>
      </div>
      <span v-else>{{ t('nav.items.nodes') }}</span>
    </template>

    <AsyncState v-if="!node" :loading="loading" :error="error" :path="`/api/v1/admin/nodes/${nodeId ?? ''}`" @retry="load" />
    <template v-else>
      <div class="mb-3 flex flex-wrap items-center gap-2">
        <NButton v-if="auth.can('nodes:write')" size="small" secondary @click="emit('edit', node)">
          <template #icon><Pencil :size="14" /></template>
          {{ t('common.edit') }}
        </NButton>
        <NButton v-if="canSpeed" size="small" secondary :loading="running" @click="openWorkbench([node.id])">
          <template #icon><Gauge :size="14" /></template>
          {{ t('nspd.run') }}
        </NButton>
        <NButton v-if="auth.can('nodes:write')" size="small" secondary @click="emit('clone', node)">
          <template #icon><Copy :size="14" /></template>
          {{ t('nodew.clone') }}
        </NButton>
        <div v-if="auth.can('nodes:write')" class="ml-auto flex items-center gap-2">
          <label class="flex items-center gap-1.5 text-[12.5px] text-ink-2">
            <NSwitch size="small" :value="node.enabled !== false" :loading="toggling" @update:value="toggleEnabled" />
            <span>{{ node.enabled !== false ? t('common.enabled') : t('common.disabled') }}</span>
          </label>
          <NButton size="small" secondary type="error" @click="remove">
            <template #icon><Trash2 :size="14" /></template>
            {{ t('common.delete') }}
          </NButton>
        </div>
      </div>

      <NTabs :value="activeTab" type="line" :tabs-padding="0" @update:value="(v: string) => emit('update:tab', v)">
        <NTabPane v-for="tb in tabs" :key="tb.name" :name="tb.name" :tab="tb.label" display-directive="if">
          <div class="pt-4">
            <div v-if="tb.name === 'overview'" class="flex flex-col gap-5">
              <dl class="m-kv">
                <dt>{{ t('node.address') }}</dt>
                <dd class="mono">{{ hostPort(node.host, node.port) || t('node.autoAddress') }}</dd>
                <dt>{{ t('spd.latency') }}</dt>
                <dd class="flex items-center gap-2">
                  <span class="num">{{ formatNodeLatency(node) }}</span>
                  <TimeText v-if="node.health_at" :value="node.health_at" class="text-[12px] text-ink-3" />
                </dd>
                <dt>{{ t('fields.egress_ip') }}</dt>
                <dd class="mono">{{ node.egress_ip || '—' }}</dd>
                <dt>{{ t('node.ratio') }}</dt>
                <dd class="num">
                  ↑ {{ formatRatio(node.ratio_up_num, node.ratio_up_den) }} · ↓ {{ formatRatio(node.ratio_down_num, node.ratio_down_den) }}
                </dd>
                <dt>{{ t('fields.tags') }}</dt>
                <dd class="flex flex-wrap gap-1">
                  <NTag v-for="tag in node.tags ?? []" :key="tag" size="small" :bordered="false">{{ tag }}</NTag>
                  <span v-if="!(node.tags ?? []).length" class="text-ink-3">—</span>
                </dd>
                <dt>{{ t('fields.visible') }}</dt>
                <dd>{{ node.visible ? t('common.yes') : t('common.no') }}</dd>
                <template v-if="node.remark">
                  <dt>{{ t('fields.remark') }}</dt>
                  <dd class="m-prewrap">{{ node.remark }}</dd>
                </template>
              </dl>
              <div>
                <div class="m-eyebrow mb-2">{{ t('node.relations') }}</div>
                <NodeRelationsPanel :node="node" />
              </div>
            </div>

            <div v-else-if="tb.name === 'speed'" class="flex flex-col gap-3">
              <AsyncState
                :loading="historyLoading && !history.length"
                :error="historyError"
                :empty="!historyLoading && !historyError && !history.length"
                :empty-title="t('nspd.noHistory')"
                empty-hint=""
                path="/api/v1/admin/speedtest-results"
                compact
                @retry="loadHistory"
              >
                <NDataTable
                  size="small"
                  :bordered="false"
                  :class="{ 'm-no-thead': isMobile }"
                  :columns="isMobile ? stackColumns(columns) : columns"
                  :data="history"
                  :row-key="(r: SpeedtestResult) => r.id"
                  :scroll-x="isMobile ? undefined : 900"
                  table-layout="fixed"
                  :max-height="480"
                />
              </AsyncState>
            </div>

            <NodeSharePanel v-else-if="tb.name === 'share'" :node="node" />

            <div v-else-if="tb.name === 'front'" class="flex flex-col gap-3">
              <p class="m-0 text-[12.5px] text-ink-3">{{ t('front.help') }}</p>
              <FrontProxyTemplates :domain="front.domain" :port="front.port" :transport="front.transport" :path="front.path" />
            </div>
          </div>
        </NTabPane>
      </NTabs>
    </template>

  </AppDialog>
</template>
