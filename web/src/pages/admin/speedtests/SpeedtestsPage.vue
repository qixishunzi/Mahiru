<script setup lang="ts">
import { computed, h, onMounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDataTable, NPagination, NTag, type DataTableColumns } from 'naive-ui'
import { Gauge } from '@lucide/vue'
import type { SpeedtestResult, SpeedtestTask } from '@/api/types'
import { speedtestApi } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import { useMetaStore } from '@/stores/meta'
import { useAuthStore } from '@/stores/auth'
import { formatBits, formatLatency, formatPercent } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'
import SpeedtestRunDialog from '@/components/ops/SpeedtestRunDialog.vue'
import { speedKindLabel, speedTargetKindLabel, speedTargetResource } from '@/components/ops/labels'
import { stackColumns } from '@/utils/stackColumns'
import { useBreakpoint } from '@/composables/useBreakpoint'

const { t } = useI18n()
const { isMobile } = useBreakpoint()
const metaStore = useMetaStore()
const auth = useAuthStore()

// Task list source: the generic resource when the backend registers it.
const useResource = ref(false)
const page = ref(1)
const pageSize = 15

const tasks = useAsync((signal) => speedtestApi.listTasks({ page: page.value, page_size: pageSize }, useResource.value, signal), {
  immediate: false,
  keepData: true,
})

onMounted(async () => {
  useResource.value = !!(await metaStore.get('speedtest-tasks').catch(() => null))
  void tasks.run()
})
watch(page, () => void tasks.run())

const selected = shallowRef<SpeedtestTask | null>(null)
const results = useAsync(
  (signal) =>
    selected.value
      ? speedtestApi.results({ task_id: selected.value.id, page_size: 200 }, signal)
      : Promise.resolve({ items: [] as SpeedtestResult[], meta: { page: 1, page_size: 0, total: 0 } }),
  { immediate: false, keepData: true },
)
watch(selected, () => void results.run())

// keep polling while the selected task may still produce results
const following = computed(() => {
  const s = selected.value?.status
  return !!selected.value && (!s || ['pending', 'queued', 'running', 'dispatched'].includes(s))
})
usePolling(() => {
  void results.reload()
  void tasks.reload()
}, 5000, following)
// the task list also refreshes when nothing is running
usePolling(() => void tasks.reload(), 30000)

watch(
  () => tasks.data.value,
  (d) => {
    if (!d) return
    if (selected.value) {
      const fresh = d.items.find((x) => x.id === selected.value!.id)
      if (fresh) selected.value = fresh
    } else if (d.items.length) {
      selected.value = d.items[0]!
    }
  },
)

const runShow = ref(false)
function onCreated(task: SpeedtestTask) {
  page.value = 1
  selected.value = task
  void tasks.run()
}

const resultRows = computed(() => results.data.value?.items ?? [])
const summary = computed(() => {
  const list = resultRows.value
  const ok = list.filter((r) => r.ok)
  const lat = ok.filter((r) => r.latency_ms > 0)
  return {
    total: list.length,
    ok: ok.length,
    failed: list.length - ok.length,
    avg: lat.length ? lat.reduce((a, r) => a + r.latency_ms, 0) / lat.length : null,
  }
})

// Remember outcome badges per task as tasks are inspected so the task list reflects failures too.
const taskOutcomes = ref<Record<string, 'all_failed' | 'partial_failed' | 'ok'>>({})
watch(
  () => [selected.value?.id, following.value, summary.value.total, summary.value.ok] as const,
  ([id, running, total, ok]) => {
    if (!id || running || total === 0) return
    taskOutcomes.value = {
      ...taskOutcomes.value,
      [id]: ok === 0 ? 'all_failed' : ok < total ? 'partial_failed' : 'ok',
    }
  },
)

function targetCell(r: SpeedtestResult) {
  const res = speedTargetResource(r.target_kind)
  return h('div', { class: 'flex min-w-0 flex-col gap-0.5 leading-snug' }, [
    res && r.target_id ? h(RefLink, { resource: res, id: r.target_id }) : h('span', { class: 'mono text-[12px]' }, r.target_id || '—'),
    h('span', { class: 'text-[11px] text-ink-3' }, speedTargetKindLabel(r.target_kind)),
  ])
}

const num = (v: number, f: (n: number) => string) => h('span', { class: 'num' }, v ? f(v) : '—')

const hasUpload = computed(() => resultRows.value.some((r) => (r.up_bps ?? 0) > 0))
const hasJitter = computed(() => resultRows.value.some((r) => r.jitter_ms > 0))

const columns = computed<DataTableColumns<SpeedtestResult>>(() => {
  const cols: DataTableColumns<SpeedtestResult> = [
    {
      key: 'server_id',
      title: t('task.server'),
      width: 132,
      ellipsis: { tooltip: true },
      render: (r) => (r.server_id ? h(RefLink, { resource: 'servers', id: r.server_id }) : h('span', t('nspd.panelSource'))),
    },
    { key: 'target', title: t('spd.target'), width: 152, render: targetCell },
    {
      key: 'ok',
      title: t('spd.ok'),
      width: 96,
      render: (r) => h(StatusTag, { value: r.ok ? 'succeeded' : 'failed' }),
    },
    { key: 'latency_ms', title: t('spd.latency'), width: 88, render: (r) => num(r.latency_ms, formatLatency) },
  ]
  if (hasJitter.value) {
    cols.push({ key: 'jitter_ms', title: t('spd.jitter'), width: 82, render: (r) => num(r.jitter_ms, formatLatency) })
  }
  cols.push(
    {
      key: 'loss_pct',
      title: t('spd.loss'),
      width: 78,
      render: (r) => h('span', { class: 'num' }, r.ok || r.loss_pct ? formatPercent(r.loss_pct) : '—'),
    },
    { key: 'down_bps', title: t('spd.down'), width: 104, render: (r) => num(r.down_bps, formatBits) },
  )
  if (hasUpload.value) {
    cols.push({ key: 'up_bps', title: t('spd.up'), width: 104, render: (r) => num(r.up_bps ?? 0, formatBits) })
  }
  cols.push(
    {
      key: 'egress_ip',
      title: t('spd.egress'),
      width: 132,
      ellipsis: { tooltip: true },
      render: (r) => h('span', { class: 'mono text-[12px]' }, r.egress_ip || '—'),
    },
    {
      key: 'asn',
      title: t('spd.asn'),
      width: 120,
      ellipsis: { tooltip: true },
      render: (r) => {
        const asn = r.asn || (r.detail?.asn != null ? String(r.detail.asn) : '')
        const country = r.country || (typeof r.detail?.country === 'string' ? r.detail.country : '')
        return h('span', { class: 'text-[12px]' }, [asn || '—', country ? ` · ${country}` : ''])
      },
    },
    { key: 'at', title: t('spd.at'), width: 120, render: (r) => h(TimeText, { value: r.at }) },
    {
      key: 'error',
      title: t('spd.error'),
      minWidth: 160,
      render: (r) =>
        r.error ? h('span', { class: 'block truncate text-bad', title: r.error }, r.error) : h('span', { class: 'text-ink-3' }, '—'),
    },
  )
  return cols
})

const taskList = computed(() => tasks.data.value?.items ?? [])
const tasksPath = computed(() => (useResource.value ? '/api/v1/admin/speedtest-tasks' : '/api/v1/admin/speedtests'))
</script>

<template>
  <div class="flex flex-col">
    <PageHeader :title="t('nav.items.speedtests')">
      <NButton v-if="auth.can('speedtests:write')" type="primary" @click="runShow = true">
        <template #icon><Gauge :size="15" /></template>
        {{ t('spd.run') }}
      </NButton>
    </PageHeader>

    <div class="grid grid-cols-1 gap-4 xl:grid-cols-[300px_minmax(0,1fr)]">
      <section class="m-panel min-w-0 self-start overflow-hidden">
        <div class="border-b border-line px-4 py-3 text-[13.5px] font-semibold">{{ t('spd.tasks') }}</div>
        <AsyncState
          :loading="tasks.loading.value && !tasks.data.value"
          :error="tasks.data.value ? null : tasks.error.value"
          :empty="!!tasks.data.value && !taskList.length"
          :path="tasksPath"
          compact
          @retry="tasks.run"
        >
          <ul class="m-0 flex list-none flex-col divide-y divide-line p-0">
            <li v-for="task in taskList" :key="task.id">
              <button
                type="button"
                class="flex w-full flex-col gap-1 px-4 py-2.5 text-left"
                :class="selected?.id === task.id ? 'bg-brand-softer' : 'hover:bg-surface-2'"
                @click="selected = task"
              >
                <span class="flex items-center justify-between gap-2">
                  <span class="truncate text-[13px] font-medium text-ink">{{ task.name || speedKindLabel(task.kind) }}</span>
                  <span class="flex flex-none items-center gap-1">
                    <StatusTag v-if="taskOutcomes[task.id] === 'all_failed'" value="failed" :label="t('spd.allFailed')" />
                    <NTag v-else-if="taskOutcomes[task.id] === 'partial_failed'" size="small" type="warning" :bordered="false">
                      {{ t('common.failed') }}
                    </NTag>
                    <StatusTag v-else-if="task.status" :value="task.status" />
                  </span>
                </span>
                <span class="flex flex-wrap items-center gap-x-2 text-[11.5px] text-ink-3">
                  <span>{{ speedKindLabel(task.kind) }}</span>
                  <span>· {{ t('spd.targetsCount', { n: (task.targets ?? []).length }) }}</span>
                  <span v-if="(task.server_ids ?? []).length">· {{ t('spd.serversCount', { n: (task.server_ids ?? []).length }) }}</span>
                  <span>· {{ task.schedule || t('spd.oneOff') }}</span>
                </span>
                <TimeText :value="task.last_run_at || task.created_at" class="text-[11.5px] text-ink-3" />
              </button>
            </li>
          </ul>
          <div v-if="(tasks.data.value?.meta.total ?? 0) > pageSize" class="flex justify-center border-t border-line px-2 py-2">
            <NPagination v-model:page="page" :page-size="pageSize" :item-count="tasks.data.value?.meta.total ?? 0" simple size="small" />
          </div>
        </AsyncState>
      </section>

      <section class="m-panel min-w-0 overflow-hidden">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
          <div class="min-w-0">
            <div class="text-[13.5px] font-semibold">{{ t('spd.results') }}</div>
            <div v-if="selected" class="mt-0.5 text-[12px] text-ink-3">
              {{ selected.name ? `${selected.name} · ${speedKindLabel(selected.kind)}` : speedKindLabel(selected.kind) }}
            </div>
          </div>
          <div v-if="selected && summary.total" class="flex flex-wrap items-center gap-2.5 text-[12.5px] text-ink-2">
            <StatusTag v-if="!following && summary.ok === 0" value="failed" :label="t('spd.allFailed')" />
            <NTag v-else-if="!following && summary.failed > 0" size="small" type="warning" :bordered="false">
              {{ t('spd.partialFailed', { n: summary.failed }) }}
            </NTag>
            <span>{{ t('spd.summaryOk', { ok: summary.ok, total: summary.total }) }}</span>
            <span v-if="summary.avg !== null">{{ t('spd.avgLatency', { v: formatLatency(summary.avg) }) }}</span>
          </div>
        </div>
        <div v-if="!selected" class="py-14 text-center text-[13px] text-ink-3">{{ t('spd.pickTask') }}</div>
        <AsyncState
          v-else
          :loading="results.loading.value && !results.data.value"
          :error="results.data.value ? null : results.error.value"
          :empty="!!results.data.value && !resultRows.length"
          :empty-title="t('spd.noResults')"
          empty-hint=""
          path="/api/v1/admin/speedtest-results"
          compact
          @retry="results.run"
        >
          <NDataTable
            size="small"
            :bordered="false"
            :class="{ 'm-no-thead': isMobile }"
            :columns="isMobile ? stackColumns(columns) : columns"
            :data="resultRows"
            :row-key="(r: SpeedtestResult) => r.id"
            :scroll-x="isMobile ? undefined : 1220"
            table-layout="fixed"
            :max-height="560"
          />
        </AsyncState>
      </section>
    </div>

    <SpeedtestRunDialog v-model:show="runShow" @created="onCreated" />
  </div>
</template>
