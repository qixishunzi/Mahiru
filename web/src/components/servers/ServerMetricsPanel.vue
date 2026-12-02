<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ServerMetric } from '@/api/types'
import { serverApi, type DashboardRange } from '@/api/ops'
import { useAsync } from '@/composables/useAsync'
import { useUiStore } from '@/stores/ui'
import { formatNumber, formatPercent, formatRate } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import RangeSelect from '@/components/common/RangeSelect.vue'
import { LazyChart } from '@/components/charts/LazyChart'
import { timeSeriesOption, type SeriesInput } from '@/components/charts/options'
import { metricPercents } from '@/components/ops/metrics'

const props = defineProps<{ serverId: string; liveSamples: ServerMetric[] }>()
const { t } = useI18n()
const ui = useUiStore()

const range = ref<DashboardRange>('1h')
const state = useAsync((signal) => serverApi.metrics(props.serverId, range.value, signal), { keepData: true })
watch(range, () => void state.run())

// Live samples are appended only for the short range, after the last stored point.
const points = computed<ServerMetric[]>(() => {
  const base = state.data.value ?? []
  if (range.value !== '1h' || !props.liveSamples.length) return base
  const last = base.length ? Date.parse(base[base.length - 1]!.ts) : 0
  return [...base, ...props.liveSamples.filter((s) => Date.parse(s.ts) > last)]
})

const pairs = (pick: (m: ServerMetric) => number | null) => points.value.map((m) => [Date.parse(m.ts), pick(m)] as [number, number | null])

function chart(series: SeriesInput[], format: (v: number) => string) {
  return timeSeriesOption(ui.themeMode, series, format, { zoom: range.value !== '1h' })
}

const cpuOpt = computed(() => chart([{ name: t('srv.chartCpu'), data: pairs((m) => m.cpu), slot: 0, area: true }], (v) => formatPercent(v)))
const memOpt = computed(() =>
  chart([{ name: t('srv.chartMem'), data: pairs((m) => metricPercents(m).mem), slot: 2, area: true }], (v) => formatPercent(v)),
)
const diskOpt = computed(() =>
  chart([{ name: t('srv.chartDisk'), data: pairs((m) => metricPercents(m).disk), slot: 3, area: true }], (v) => formatPercent(v)),
)
const netOpt = computed(() =>
  chart(
    [
      { name: t('srv.seriesRx'), data: pairs((m) => m.net_rx_rate), slot: 0 },
      { name: t('srv.seriesTx'), data: pairs((m) => m.net_tx_rate), slot: 1 },
    ],
    (v) => formatRate(v),
  ),
)
const connOpt = computed(() =>
  chart(
    [
      { name: t('srv.seriesTcp'), data: pairs((m) => m.tcp_conns), slot: 0 },
      { name: t('srv.seriesUdp'), data: pairs((m) => m.udp_conns), slot: 2 },
    ],
    (v) => formatNumber(Math.round(v)),
  ),
)
const loadOpt = computed(() => chart([{ name: t('srv.chartLoad'), data: pairs((m) => m.load1), slot: 0 }], (v) => v.toFixed(2)))

const charts = computed(() => [
  { key: 'cpu', title: t('srv.chartCpu'), option: cpuOpt.value },
  { key: 'mem', title: t('srv.chartMem'), option: memOpt.value },
  { key: 'net', title: t('srv.chartNet'), option: netOpt.value },
  { key: 'conn', title: t('srv.chartConns'), option: connOpt.value },
  { key: 'disk', title: t('srv.chartDisk'), option: diskOpt.value },
  { key: 'load', title: t('srv.chartLoad'), option: loadOpt.value },
])
</script>

<template>
  <div class="flex flex-col gap-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <RangeSelect v-model="range" />
      <span v-if="range === '1h' && liveSamples.length" class="text-[12px] text-ink-3">{{ t('srv.liveAppend') }}</span>
    </div>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.error.value"
      :empty="!state.loading.value && !state.error.value && points.length === 0"
      :empty-title="t('srv.noMetrics')"
      empty-hint=""
      :path="`/api/v1/admin/servers/${serverId}/metrics`"
      @retry="state.run"
    >
      <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
        <section v-for="c in charts" :key="c.key" class="m-panel px-4 pb-2 pt-4">
          <h3 class="m-0 mb-2 text-[13.5px] font-semibold">{{ c.title }}</h3>
          <component :is="LazyChart" :option="c.option" height="220px" />
        </section>
      </div>
    </AsyncState>
  </div>
</template>
