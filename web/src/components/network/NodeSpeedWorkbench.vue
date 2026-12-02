<script setup lang="ts">
import { computed, h, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDataTable, NInput, NModal, NRadioButton, NRadioGroup, NSelect, NSpin, NTooltip, type DataTableColumns } from 'naive-ui'
import { Gauge, History, Search, Zap } from '@lucide/vue'
import { adminApi } from '@/api'
import { resourceApi } from '@/api/resources'
import type { Node, Server, SpeedtestResult } from '@/api/types'
import { reportError } from '@/services/feedback'
import { formatDateTime, formatLatency, formatLimitRate } from '@/utils/format'
import { countryFlag, protocolName } from './display'
import {
  PANEL_SOURCE,
  anyRunning,
  clearResults,
  loadLatest,
  rememberChoice,
  runTests,
  workbench,
  type Measure,
  type SpeedMode,
} from './useSpeedWorkbench'

// 节点测速: every node in one table. Speed = a timed download through the
// node (plus latency), latency = three requests to Cloudflare's 204 page
// (the mean of the fastest two); both report the exit IP. Tests run from the
// panel itself or from a server; one source runs them one after another.
const emit = defineEmits<{ history: [nodeId: string] }>()
const { t } = useI18n()

const nodes = shallowRef<Node[]>([])
const servers = shallowRef<Server[]>([])
const panelSource = ref<{ available: boolean; reason: string }>({ available: false, reason: '' })
const checked = ref<string[]>([])
const search = ref('')
const loading = ref(false)

const serverName = computed(() => new Map(servers.value.map((s) => [s.id, s.name])))

async function load() {
  loading.value = true
  try {
    const [n, s, src] = await Promise.all([
      resourceApi.all<Node>('nodes'),
      resourceApi.all<Server>('servers'),
      adminApi.get<{ panel: { available: boolean; reason: string } }>('/speedtests/sources'),
      loadLatest(),
    ])
    nodes.value = n.filter((x) => x.enabled !== false)
    servers.value = s
    panelSource.value = src.panel
    fixSource()
  } catch (e) {
    reportError(e)
  } finally {
    loading.value = false
  }
}

/** The remembered source, unless it can no longer test (then the panel, or the first online server). */
function fixSource() {
  const online = servers.value.filter((s) => s.status === 'online')
  const ok = (v: string) => (v === PANEL_SOURCE ? panelSource.value.available : online.some((s) => s.id === v))
  if (ok(workbench.source)) return
  workbench.source = panelSource.value.available ? PANEL_SOURCE : (online[0]?.id ?? PANEL_SOURCE)
}

watch(
  () => workbench.show,
  (s) => {
    if (!s) return
    if (workbench.preselect.length) {
      checked.value = [...workbench.preselect]
      workbench.preselect = []
    }
    void load()
  },
  { immediate: true },
)

const sourceOptions = computed(() => [
  { value: PANEL_SOURCE, label: t('nspd.panelSource'), disabled: !panelSource.value.available },
  ...servers.value.map((s) => ({ value: s.id, label: s.name, disabled: s.status !== 'online' })),
])

const rows = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return nodes.value
  return nodes.value.filter((n) => `${n.name} ${serverName.value.get(n.server_id ?? '') ?? ''}`.toLowerCase().includes(q))
})

function sourceLabel(r: SpeedtestResult) {
  return r.server_id ? (serverName.value.get(r.server_id) ?? r.server_id) : t('nspd.panelSource')
}

function start(ids: string[], mode: SpeedMode) {
  if (!ids.length) return
  rememberChoice()
  void runTests(ids, mode)
}

function errorText(m: Measure): string {
  if (m.error === 'timeout') return t('nspd.timeout')
  return m.error || m.result?.error || t('nspd.failed')
}

/** A measured value with its tooltip (time, source, threads) or the failure. */
function valueCell(m: Measure | undefined, value: (r: SpeedtestResult) => string) {
  if (m?.state === 'running') return h(NSpin, { size: 14 })
  const r = m?.result
  if (m?.state === 'error' || (r && !r.ok)) {
    return h(NTooltip, { style: { maxWidth: '360px' } }, {
      trigger: () => h('span', { class: 'cursor-help text-[12.5px] text-bad underline decoration-dotted' }, t('nspd.failed')),
      default: () => errorText(m!),
    })
  }
  if (!r) return h('span', { class: 'text-ink-3' }, '—')
  const extra = r.detail?.threads ? ` · ${t('nspd.threadsN', { n: r.detail.threads })}` : ''
  return h(NTooltip, null, {
    trigger: () => h('span', { class: 'num cursor-default' }, value(r)),
    default: () => `${formatDateTime(r.at)} · ${sourceLabel(r)}${extra}`,
  })
}

function actionButton(icon: typeof Gauge, label: string, disabled: boolean, onClick: () => void, tone: string) {
  return h(NTooltip, null, {
    trigger: () =>
      h(
        NButton,
        { size: 'tiny', quaternary: true, circle: true, disabled, 'aria-label': label, onClick },
        { icon: () => h(icon, { size: 14, class: tone }) },
      ),
    default: () => label,
  })
}

const columns = computed<DataTableColumns<Node>>(() => [
  { type: 'selection', width: 36 },
  {
    key: 'name',
    title: t('nspd.node'),
    minWidth: 220,
    ellipsis: { tooltip: true },
    render: (n) => {
      const flag = countryFlag(n.country_code)
      return h('span', { class: 'flex min-w-0 flex-col leading-tight' }, [
        h('span', { class: 'truncate font-medium' }, `${flag ? flag + ' ' : ''}${n.name}`),
        h(
          'span',
          { class: 'truncate text-[12px] text-ink-3' },
          [n.protocol ? protocolName(n.protocol) : '', serverName.value.get(n.server_id ?? '')].filter(Boolean).join(' · '),
        ),
      ])
    },
  },
  {
    key: 'speed',
    title: t('nspd.speed'),
    width: 150,
    render: (n) => {
      const m = workbench.nodes[n.id]
      return h('span', { class: 'flex items-center gap-1.5' }, [
        actionButton(Gauge, t('nspd.runSpeed'), m?.speed.state === 'running', () => start([n.id], 'speed'), 'text-[#d9822b]'),
        valueCell(m?.speed, (r) => formatLimitRate(r.down_bps, '—')),
      ])
    },
  },
  {
    key: 'latency',
    title: t('nspd.latency'),
    width: 120,
    render: (n) => {
      const m = workbench.nodes[n.id]
      return h('span', { class: 'flex items-center gap-1.5' }, [
        actionButton(Zap, t('nspd.runLatency'), m?.latency.state === 'running', () => start([n.id], 'latency'), 'text-brand'),
        valueCell(m?.latency, (r) => formatLatency(r.latency_ms)),
      ])
    },
  },
  {
    key: 'egress',
    title: t('nspd.egress'),
    width: 150,
    render: (n) => {
      const m = workbench.nodes[n.id]
      const ip = m?.speed.result?.egress_ip || m?.latency.result?.egress_ip
      const newer = m && m.speed.result && m.latency.result && m.latency.result.at > m.speed.result.at ? m.latency.result.egress_ip : ''
      const v = newer || ip
      return v ? h('span', { class: 'mono text-[12px]' }, v) : h('span', { class: 'text-ink-3' }, '—')
    },
  },
  {
    key: 'history',
    title: '',
    width: 44,
    render: (n) => actionButton(History, t('nspd.history'), false, () => emit('history', n.id), 'text-ink-2'),
  },
])

const running = computed(() => anyRunning())
const runningCount = computed(() => Object.keys(workbench.nodes).filter((id) => {
  const m = workbench.nodes[id]!
  return m.latency.state === 'running' || m.speed.state === 'running'
}).length)

function collapse() {
  workbench.show = false
  workbench.collapsed = true
}
function close(v: boolean) {
  if (v) return
  workbench.show = false
  workbench.collapsed = false
}
function reopen() {
  workbench.show = true
  workbench.collapsed = false
}
</script>

<template>
  <NModal
    :show="workbench.show"
    preset="card"
    :title="t('nspd.title')"
    style="width: min(1080px, calc(100vw - 32px))"
    :bordered="false"
    :mask-closable="false"
    :close-on-esc="false"
    @mask-click="collapse"
    @esc="collapse"
    @update:show="close"
  >
    <div class="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2">
      <label class="flex items-center gap-2 text-[13px]">
        <span class="text-ink-2">{{ t('nspd.source') }}</span>
        <NSelect
          v-model:value="workbench.source"
          :options="sourceOptions"
          size="small"
          style="width: 200px"
          :consistent-menu-width="false"
        />
      </label>
      <label class="flex items-center gap-2 text-[13px]">
        <span class="text-ink-2">{{ t('nspd.threads') }}</span>
        <NRadioGroup v-model:value="workbench.threads" size="small">
          <NRadioButton :value="1" :label="t('nspd.single')" />
          <NRadioButton :value="8" :label="t('nspd.multi')" />
        </NRadioGroup>
      </label>
      <NInput v-model:value="search" size="small" clearable :placeholder="t('common.search')" style="width: 180px" class="ml-auto">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
    </div>
    <p v-if="workbench.source === 'panel' && !panelSource.available && panelSource.reason" class="m-0 mb-2 text-[12px] text-warn">
      {{ t('nspd.panelUnavailable') }}
    </p>
    <NDataTable
      v-model:checked-row-keys="checked"
      :columns="columns"
      :data="rows"
      :row-key="(n: Node) => n.id"
      :loading="loading && !nodes.length"
      size="small"
      :max-height="'min(56vh, 560px)'"
      :scroll-x="680"
      virtual-scroll
    />
    <div class="mt-3 flex flex-wrap items-center gap-2">
      <span class="ml-auto" />
      <NButton size="small" quaternary :disabled="running" @click="clearResults">{{ t('nspd.clear') }}</NButton>
      <NButton size="small" :disabled="!checked.length" @click="start(checked, 'latency')">
        <template #icon><Zap :size="14" /></template>
        {{ t('nspd.batchLatency', { n: checked.length }) }}
      </NButton>
      <NButton size="small" type="primary" :disabled="!checked.length" @click="start(checked, 'speed')">
        <template #icon><Gauge :size="14" /></template>
        {{ t('nspd.batchSpeed', { n: checked.length }) }}
      </NButton>
    </div>
  </NModal>
  <button
    v-if="workbench.collapsed && !workbench.show"
    type="button"
    class="fixed right-0 top-1/2 z-[1900] flex -translate-y-1/2 items-center gap-1.5 rounded-l-full border border-r-0 border-line"
    :class="'bg-surface py-2 pl-3 pr-2.5 text-[12.5px] shadow-md hover:text-brand'"
    :aria-label="t('nspd.title')"
    @click="reopen"
  >
    <NSpin v-if="running" :size="14" />
    <Gauge v-else :size="15" />
    <span>{{ running ? t('nspd.runningN', { n: runningCount }) : t('nspd.title') }}</span>
  </button>
</template>
